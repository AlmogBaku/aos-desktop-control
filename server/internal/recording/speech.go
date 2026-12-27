package recording

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
)

// Transcriber sends speech to an OpenAI-compatible service. The key file is read for each piece, so
// a changed key needs no restart.
func Transcriber(url, model, keyFile string) func(context.Context, string, []byte) (string, error) {
	return func(ctx context.Context, name string, audio []byte) (string, error) {
		key, err := os.ReadFile(keyFile)
		if err != nil {
			return "", errors.New("the voice key file cannot be read")
		}
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		_ = form.WriteField("model", model)
		_ = form.WriteField("response_format", "json")
		file, err := form.CreateFormFile("file", name)
		if err != nil {
			return "", err
		}
		_, _ = file.Write(audio) // a bytes.Buffer takes everything
		if err := form.Close(); err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(key)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", errors.New("the voice service is not answering")
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return "", fmt.Errorf("the voice service answered %d", res.StatusCode)
		}
		var out struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
			return "", errors.New("the voice service sent no text")
		}
		return strings.Join(strings.Fields(out.Text), " "), nil
	}
}
