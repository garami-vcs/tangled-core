package repohost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
)

type AshiDriver struct {
	client *http.Client
}

func NewAshiDriver(socketPath string) *AshiDriver {
	transport := &http.Transport{}
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	}
	return &AshiDriver{
		client: &http.Client{Transport: transport},
	}
}

func (d *AshiDriver) Create(ctx context.Context, request CreateRequest) error {
	if request.Source != "" {
		return fmt.Errorf("%w: native repositories cannot import a source in v1", ErrUnsupported)
	}
	return d.jsonRequest(ctx, http.MethodPost, "/v1/repositories", map[string]string{
		"repositoryId":    request.RepoDid,
		"defaultBookmark": request.DefaultBookmark,
	})
}

func (d *AshiDriver) Inspect(ctx context.Context, repoDid, _ string) error {
	return d.jsonRequest(ctx, http.MethodGet, repositoryPath(repoDid), nil)
}

func (d *AshiDriver) SetDefaultBookmark(
	ctx context.Context,
	repoDid string,
	_ string,
	defaultBookmark string,
) error {
	return d.jsonRequest(
		ctx,
		http.MethodPut,
		repositoryPath(repoDid)+"/default-bookmark",
		map[string]string{"defaultBookmark": defaultBookmark},
	)
}

func (d *AshiDriver) Delete(ctx context.Context, repoDid, _ string) error {
	return d.jsonRequest(ctx, http.MethodDelete, repositoryPath(repoDid), nil)
}

func (d *AshiDriver) Restore(ctx context.Context, repoDid, _ string) error {
	return d.jsonRequest(ctx, http.MethodPost, repositoryPath(repoDid)+"/restore", nil)
}

func (d *AshiDriver) jsonRequest(
	ctx context.Context,
	method string,
	path string,
	body any,
) error {
	var encoded bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&encoded).Encode(body); err != nil {
			return fmt.Errorf("encode Ashi lifecycle request: %w", err)
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://ashi"+path, &encoded)
	if err != nil {
		return fmt.Errorf("build Ashi lifecycle request: %w", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := d.client.Do(request)
	if err != nil {
		return fmt.Errorf("call Ashi lifecycle API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Ashi lifecycle API returned %s", response.Status)
	}
	return nil
}

func repositoryPath(repoDid string) string {
	return "/v1/repositories/" + url.PathEscape(repoDid)
}
