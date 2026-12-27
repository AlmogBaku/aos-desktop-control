package input

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestTypedTextIsCountedNotKept(t *testing.T) {
	tr := Tracker{Grab: func(string) string { return "000000.png" }}
	var events []Event
	send := func(msgs ...string) {
		for _, m := range msgs {
			events = append(events, tr.Message(m, 100)...)
		}
	}
	send("kd,65513", "kr") // Alt+Tab to another window: its release never comes
	for _, r := range "zqx" {
		send(fmt.Sprintf("kd,%d", r), fmt.Sprintf("ku,%d", r))
	}
	send("co,end,שלום", "cw,cGxhbnRlZA==", fmt.Sprintf("kd,%d", symEnter))
	b, _ := json.Marshal(events)
	for _, secret := range []string{"zqx", "שלום", "cGxh", "planted", `"z"`} {
		if strings.Contains(string(b), secret) {
			t.Errorf("%q is in the events: %s", secret, b)
		}
	}
	if !strings.Contains(string(b), `"type":"typed","len":7,"ended_by":"Enter"`) {
		t.Errorf("no count of 7: %s", b)
	}
}
