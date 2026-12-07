package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Label is the subset of a GitHub label this action manages.
type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
	Description string `json:"description,omitempty"`
}

// ApplyLabel ensures label exists, adds it to the issue and removes every other label in
// stale that is currently present. A label definition that does not exist yet is created.
// Non-fatal problems are returned as notes; the caller decides how to report them.
func (c *Client) ApplyLabel(ctx context.Context, repo string, issue int, label Label, stale []string) (notes []string, err error) {
	if issue <= 0 {
		return nil, fmt.Errorf("invalid issue number %d", issue)
	}
	if label.Name == "" {
		return nil, errors.New("label name is empty")
	}
	base, err := repoPath(repo)
	if err != nil {
		return nil, err
	}

	current, err := c.issueLabels(ctx, base, issue)
	if err != nil {
		// Adding the label is still useful; stale cleanup and the lookup can be retried next run.
		notes = append(notes, "could not read the current labels: "+err.Error())
	}
	if err := c.ensureLabel(ctx, base, label); err != nil {
		return notes, err
	}
	path := fmt.Sprintf("%s/issues/%d/labels", base, issue)
	if err := c.do(ctx, "POST", path, map[string][]string{"labels": {label.Name}}, nil); err != nil {
		return notes, fmt.Errorf("adding label %q: %w", label.Name, err)
	}

	for _, name := range current {
		if strings.EqualFold(name, label.Name) || !containsFold(stale, name) {
			continue
		}
		path := fmt.Sprintf("%s/issues/%d/labels/%s", base, issue, url.PathEscape(name))
		if err := c.do(ctx, "DELETE", path, nil, nil); err != nil {
			var ae *APIError
			if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
				continue // somebody else removed it
			}
			notes = append(notes, fmt.Sprintf("could not remove stale label %q: %v", name, err))
		}
	}
	return notes, nil
}

// issueLabels lists the labels currently on an issue.
func (c *Client) issueLabels(ctx context.Context, base string, issue int) ([]string, error) {
	var names []string
	for page := 1; page <= maxPages; page++ {
		var batch []Label
		path := fmt.Sprintf("%s/issues/%d/labels?per_page=%d&page=%d", base, issue, perPage, page)
		if err := c.do(ctx, "GET", path, nil, &batch); err != nil {
			return names, err
		}
		for _, l := range batch {
			names = append(names, l.Name)
		}
		if len(batch) < perPage {
			return names, nil
		}
	}
	return names, fmt.Errorf("the issue has more than %d labels", maxPages*perPage)
}

// ensureLabel creates label if it does not exist yet.
func (c *Client) ensureLabel(ctx context.Context, base string, label Label) error {
	path := base + "/labels/" + url.PathEscape(label.Name)
	var existing Label
	err := c.do(ctx, "GET", path, nil, &existing)
	if err == nil {
		return nil
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
		return fmt.Errorf("looking up label %q: %w", label.Name, err)
	}

	if err := c.do(ctx, "POST", base+"/labels", label, nil); err != nil {
		// Another run may have created the label between the lookup and the creation; GitHub
		// answers 422 in that case. Confirm the label exists instead of failing.
		var conflict *APIError
		if errors.As(err, &conflict) && conflict.Status == http.StatusUnprocessableEntity {
			if lookupErr := c.do(ctx, "GET", path, nil, &existing); lookupErr == nil {
				return nil
			}
		}
		return fmt.Errorf("creating label %q: %w", label.Name, err)
	}
	return nil
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
