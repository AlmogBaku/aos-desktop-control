package machine

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

const (
	networkName = "aos-desktop-control"
	label       = "com.aos-desktop-control.machine"
	helperPort  = "8081"
	screenPort  = "8080"
)

// subnet is the firewall's too (firewall/apply.sh): it closes everything private to this range.
var subnet = netip.MustParsePrefix("172.30.44.0/24")

//go:embed seccomp.json
var seccomp string

// Limits is what one container may use.
type Limits struct {
	MemoryBytes int64
	CPUs        float64
}

// Docker runs machines as containers on this host.
type Docker struct {
	api      *client.Client
	image    string
	limits   Limits
	features []string
}

// NewDocker connects to Docker, and makes the machines' network when it is missing.
func NewDocker(ctx context.Context, image string, limits Limits, features []string) (*Docker, error) {
	api, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	if _, err := api.ImageInspect(ctx, image); err != nil {
		return nil, fmt.Errorf("the machine image %s: %w", image, err)
	}
	d := &Docker{api: api, image: image, limits: limits, features: features}
	return d, d.ensureNetwork(ctx)
}

func (d *Docker) ensureNetwork(ctx context.Context) error {
	got, err := d.api.NetworkInspect(ctx, networkName, client.NetworkInspectOptions{})
	if err == nil {
		for _, c := range got.Network.IPAM.Config {
			if c.Subnet == subnet {
				return nil
			}
		}
		return fmt.Errorf("the network %s exists with another range than %s: remove it", networkName, subnet)
	}
	if !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("docker network: %w", err)
	}
	_, err = d.api.NetworkCreate(ctx, networkName, client.NetworkCreateOptions{
		Driver:  "bridge",
		IPAM:    &network.IPAM{Config: []network.IPAMConfig{{Subnet: subnet}}},
		Options: map[string]string{"com.docker.network.bridge.enable_icc": "false"}, // no machine reaches another
	})
	if err != nil {
		return fmt.Errorf("docker network: %w", err)
	}
	return nil
}

func (d *Docker) Start(ctx context.Context, name string, mode Mode) (*Machine, error) {
	m := &Machine{Secret: Random(32)}
	created, err := d.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "aos-desktop-control-" + name + "-" + Random(3),
		Config: &container.Config{
			Image:  d.image,
			Labels: map[string]string{label: name},
			Env: []string{
				"MACHINE_SECRET=" + m.Secret, "MACHINE_MODE=" + string(mode),
				"MACHINE_FEATURES=" + strings.Join(d.features, ","),
			},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    networkName,
			AutoRemove:     true,
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges", "seccomp=" + seccomp},
			Tmpfs:          map[string]string{"/tmp": "exec,mode=1777,size=2g"},
			ShmSize:        1 << 30,
			LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "5m", "max-file": "1"}},
			Resources: container.Resources{
				Memory: d.limits.MemoryBytes, MemorySwap: d.limits.MemoryBytes,
				NanoCPUs: int64(d.limits.CPUs * 1e9), CPUShares: 128, // when the CPU is full, the host's other work goes first
				PidsLimit: ptr(int64(1024)),
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create the container: %w", err)
	}
	m.ID = created.ID
	fail := func(err error) (*Machine, error) {
		return nil, errors.Join(err, d.Stop(context.WithoutCancel(ctx), m.ID))
	}
	if _, err := d.api.ContainerStart(ctx, m.ID, client.ContainerStartOptions{}); err != nil {
		return fail(fmt.Errorf("start the container: %w", err))
	}
	info, err := d.api.ContainerInspect(ctx, m.ID, client.ContainerInspectOptions{})
	if err != nil {
		return fail(fmt.Errorf("inspect the container: %w", err))
	}
	ep := info.Container.NetworkSettings.Networks[networkName]
	if ep == nil || !ep.IPAddress.IsValid() {
		return fail(errors.New("the container has no address"))
	}
	m.Helper, m.Screen = ep.IPAddress.String()+":"+helperPort, ep.IPAddress.String()+":"+screenPort
	return m, nil
}

func (d *Docker) Stop(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Nothing in a container is worth a clean stop: what must stay was read out before.
	_, err := d.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) && !cerrdefs.IsConflict(err) { // conflict: already being removed
		return fmt.Errorf("remove the container: %w", err)
	}
	return nil
}

func (d *Docker) List(ctx context.Context) ([]string, error) {
	got, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("label", label)})
	if err != nil {
		return nil, fmt.Errorf("list the containers: %w", err)
	}
	ids := make([]string, 0, len(got.Items))
	for _, c := range got.Items {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

func ptr[T any](v T) *T { return &v }
