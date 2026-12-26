package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

var (
	ErrContainerNotFound  = errors.New("container not found")
	ErrInvalidContainerID = errors.New("invalid container id")
)

var containerIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

type Client struct {
	http *http.Client
}

type Container struct {
	ID      string   `json:"id"`
	Names   []string `json:"names"`
	Image   string   `json:"image"`
	State   string   `json:"state"`
	Status  string   `json:"status"`
	Created int64    `json:"created"`
}

type containerInspect struct {
	Config struct {
		Tty bool `json:"Tty"`
	} `json:"Config"`
}

type errorResponse struct {
	Message string `json:"message"`
}

// apiError is an error Docker itself answered with.
type apiError struct {
	status  string
	message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("docker: %s: %s", e.status, e.message)
}

func New(socketPath string) *Client {

	var dialer net.Dialer

	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}}}
}

func ValidContainerID(id string) bool {
	return containerIDPattern.MatchString(id)
}

// Returns a list of all containers
func (c *Client) Containers(ctx context.Context) ([]Container, error) {

	resp, err := c.get(ctx, "/containers/json", url.Values{"all": {"1"}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	out := []Container{}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}

	return out, nil
}

// Reports whether the container runs with a TTY
func (c *Client) Inspect(ctx context.Context, id string) (tty bool, err error) {

	if !ValidContainerID(id) {
		return false, ErrInvalidContainerID
	}

	resp, err := c.get(ctx, "/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	var info containerInspect
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return false, err
	}

	return info.Config.Tty, nil
}

// Opens a followed log stream with timestamps
func (c *Client) Logs(ctx context.Context, id string, tail int, since int64) (io.ReadCloser, error) {

	if !ValidContainerID(id) {
		return nil, ErrInvalidContainerID
	}

	q := url.Values{
		"follow":     {"1"},
		"stdout":     {"1"},
		"stderr":     {"1"},
		"timestamps": {"1"},
		"tail":       {strconv.Itoa(tail)},
	}
	if since > 0 {
		q.Set("since", strconv.FormatInt(since, 10))
	}

	resp, err := c.get(ctx, "/containers/"+url.PathEscape(id)+"/logs", q)
	if err != nil {
		return nil, err
	}

	return resp.Body, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values) (*http.Response, error) {

	url := "http://docker" + path
	if len(q) > 0 {
		url += "?" + q.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrContainerNotFound
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		var body errorResponse
		json.NewDecoder(resp.Body).Decode(&body)
		return nil, &apiError{status: resp.Status, message: body.Message}
	}

	return resp, nil
}
