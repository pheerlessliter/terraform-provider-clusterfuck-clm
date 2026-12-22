package provider

import (
	"context"
	"encoding/json"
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

func (c *client) get(ctx context.Context, path string, query url.Values, out any) error {
	address := c.url + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "terraform-provider-clusterfuck-clm/"+c.version)
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var problem struct{ Message string }
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if json.Unmarshal(body, &problem) != nil || problem.Message == "" {
			problem.Message = "is this the address of ClusterFuck CLM?"
		}
		if res.StatusCode == http.StatusUnauthorized {
			problem.Message = "the API token was not accepted. It may have expired"
		}
		return fmt.Errorf("%s answered %s: %s", path, res.Status, problem.Message)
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
