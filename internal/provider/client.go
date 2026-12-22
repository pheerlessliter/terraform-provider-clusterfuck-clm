package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type client struct {
	url, token, version string
	http                *http.Client
}

func newClient(address, token, version string) (*client, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("%q is not a web address, such as https://clm.example.com", address)
	}
	return &client{
		url:     strings.TrimRight(address, "/") + "/api/v1",
		token:   token,
		version: version,
		http:    &http.Client{Timeout: time.Minute},
	}, nil
}

// refusal is an answer other than success.
type refusal struct {
	status int
	text   string
}

func (r *refusal) Error() string { return r.text }

// gone tells whether err means that something does not exist any more.
func gone(err error) bool {
	var r *refusal
	return errors.As(err, &r) && r.status == http.StatusNotFound
}

func (c *client) get(ctx context.Context, path string, query url.Values, out any) error {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// do sends in as JSON and reads the answer into out. Either can be nil.
// Headers are pairs of a name and a value.
func (c *client) do(ctx context.Context, method, path string, in, out any, headers ...string) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "terraform-provider-clusterfuck-clm/"+c.version)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	path, _, _ = strings.Cut(path, "?")
	if res.StatusCode/100 != 2 {
		var problem struct{ Message string }
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if json.Unmarshal(body, &problem) != nil || problem.Message == "" {
			problem.Message = "is this the address of ClusterFuck CLM?"
			if res.StatusCode == http.StatusNotFound {
				// Only the app itself can say that something is gone.
				return fmt.Errorf("%s answered %s: %s", path, res.Status, problem.Message)
			}
		}
		if res.StatusCode == http.StatusUnauthorized {
			problem.Message = "the API token was not accepted. It may have expired"
		}
		return &refusal{res.StatusCode, fmt.Sprintf("%s answered %s: %s", path, res.Status, problem.Message)}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("could not read the answer of %s. Is this the address of ClusterFuck CLM? %w", path, err)
	}
	return nil
}

const pageSize = 500 // the most that the API allows

// pages reads every page of a list.
func pages[T any](ctx context.Context, c *client, path string, query url.Values) ([]T, error) {
	all := []T{}
	for {
		query.Set("limit", strconv.Itoa(pageSize))
		query.Set("offset", strconv.Itoa(len(all)))
		var page struct {
			Items []T
			Total int
		}
		if err := c.get(ctx, path, query, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if len(page.Items) == 0 || len(all) >= page.Total {
			return all, nil
		}
	}
}
