package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakeLabelServer implements the label endpoints for issue 7 of acme/widgets.
type fakeLabelServer struct {
	mu       sync.Mutex
	defined  map[string]Label
	issue    map[string]bool
	requests []string
	fail     func(r *http.Request) (status int, body string) // optional error injection
	creates  int
}

func (f *fakeLabelServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())

	if r.Header.Get("Authorization") != "Bearer "+token {
		http.Error(w, `{"message":"Bad credentials"}`, 401)
		return
	}
	if f.fail != nil {
		if status, body := f.fail(r); status != 0 {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
			return
		}
	}

	const defs = "/repos/acme/widgets/labels"
	const issueLabels = "/repos/acme/widgets/issues/7/labels"
	switch {
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, defs+"/"):
		name := strings.TrimPrefix(r.URL.Path, defs+"/")
		label, ok := f.defined[name]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, 404)
			return
		}
		json.NewEncoder(w).Encode(label)
	case r.Method == "POST" && r.URL.Path == defs:
		var in Label
		json.NewDecoder(r.Body).Decode(&in)
		if _, ok := f.defined[in.Name]; ok {
			http.Error(w, `{"message":"Validation Failed"}`, 422)
			return
		}
		f.defined[in.Name] = in
		f.creates++
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(in)
	case r.Method == "GET" && r.URL.Path == issueLabels:
		json.NewEncoder(w).Encode(f.issueList())
	case r.Method == "POST" && r.URL.Path == issueLabels:
		var in struct {
			Labels []string `json:"labels"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		for _, name := range in.Labels {
			f.issue[name] = true
		}
		json.NewEncoder(w).Encode(f.issueList())
	case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, issueLabels+"/"):
		name := strings.TrimPrefix(r.URL.Path, issueLabels+"/")
		if !f.issue[name] {
			http.Error(w, `{"message":"Not Found"}`, 404)
			return
		}
		delete(f.issue, name)
		json.NewEncoder(w).Encode(f.issueList())
	default:
		http.Error(w, `{"message":"unexpected route"}`, 404)
	}
}

func (f *fakeLabelServer) issueList() []Label {
	out := make([]Label, 0, len(f.issue))
	for name := range f.issue {
		out = append(out, Label{Name: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (f *fakeLabelServer) issueNames() []string {
	var out []string
	for _, l := range f.issueList() {
		out = append(out, l.Name)
	}
	return out
}

func setupLabels(t *testing.T, issue ...string) (*Client, *fakeLabelServer) {
	t.Helper()
	f := &fakeLabelServer{defined: map[string]Label{}, issue: map[string]bool{}}
	for _, name := range issue {
		f.issue[name] = true
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, token, false)
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

var testSizes = []string{"size/micro", "size/small", "size/medium", "size/large", "size/huge"}

func TestApplyLabelCreatesAddsAndRemovesStale(t *testing.T) {
	c, f := setupLabels(t, "bug", "size/huge")
	label := Label{Name: "size/micro", Color: "0e8a16", Description: "1-10 changed lines"}
	notes, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, label, testSizes)
	if err != nil || len(notes) != 0 {
		t.Fatalf("notes=%v err=%v", notes, err)
	}
	if got := f.defined["size/micro"]; got != label {
		t.Errorf("created label = %+v, want %+v", got, label)
	}
	if f.creates != 1 {
		t.Errorf("created %d labels, want 1", f.creates)
	}
	if got := strings.Join(f.issueNames(), ","); got != "bug,size/micro" {
		t.Errorf("issue labels = %q, want bug,size/micro", got)
	}
	wantDelete := "DELETE /repos/acme/widgets/issues/7/labels/size%2Fhuge"
	for _, r := range f.requests {
		if r == wantDelete {
			return
		}
	}
	t.Errorf("stale label not removed through the escaped path; requests=%v", f.requests)
}

func TestApplyLabelReusesExistingDefinition(t *testing.T) {
	c, f := setupLabels(t)
	existing := Label{Name: "size/small", Color: "123456", Description: "maintainer's own label"}
	f.defined[existing.Name] = existing
	notes, err := c.ApplyLabel(context.Background(), "acme/widgets", 7,
		Label{Name: "size/small", Color: "5eb95e", Description: "11-200 changed lines"}, testSizes)
	if err != nil || len(notes) != 0 {
		t.Fatalf("notes=%v err=%v", notes, err)
	}
	if f.creates != 0 {
		t.Errorf("recreated an existing label (%d creates)", f.creates)
	}
	if got := f.defined["size/small"]; got != existing {
		t.Errorf("existing label was modified: %+v", got)
	}
}

func TestApplyLabelRecoversFromCreateRace(t *testing.T) {
	c, f := setupLabels(t)
	label := Label{Name: "size/medium", Color: "fbca04", Description: "201-600 changed lines"}
	f.fail = func(r *http.Request) (int, string) {
		if r.Method == "POST" && r.URL.Path == "/repos/acme/widgets/labels" {
			f.defined[label.Name] = label // the competing run wins
			return 422, `{"message":"Validation Failed"}`
		}
		return 0, ""
	}
	notes, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, label, testSizes)
	if err != nil || len(notes) != 0 {
		t.Fatalf("notes=%v err=%v", notes, err)
	}
	if got := strings.Join(f.issueNames(), ","); got != "size/medium" {
		t.Errorf("issue labels = %q", got)
	}
}

func TestApplyLabelNonFatalProblemsAreNotes(t *testing.T) {
	t.Run("cannot list current labels", func(t *testing.T) {
		c, f := setupLabels(t)
		f.fail = func(r *http.Request) (int, string) {
			if r.Method == "GET" && r.URL.Path == "/repos/acme/widgets/issues/7/labels" {
				return 500, `{"message":"boom"}`
			}
			return 0, ""
		}
		notes, err := c.ApplyLabel(context.Background(), "acme/widgets", 7,
			Label{Name: "size/micro"}, testSizes)
		if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "current labels") {
			t.Fatalf("notes=%v err=%v", notes, err)
		}
		if got := strings.Join(f.issueNames(), ","); got != "size/micro" {
			t.Errorf("label was not applied: %q", got)
		}
	})

	t.Run("cannot remove stale label", func(t *testing.T) {
		c, f := setupLabels(t, "size/huge")
		f.fail = func(r *http.Request) (int, string) {
			if r.Method == "DELETE" {
				return 500, `{"message":"boom"}`
			}
			return 0, ""
		}
		notes, err := c.ApplyLabel(context.Background(), "acme/widgets", 7,
			Label{Name: "size/micro"}, testSizes)
		if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "size/huge") {
			t.Fatalf("notes=%v err=%v", notes, err)
		}
		if got := strings.Join(f.issueNames(), ","); got != "size/huge,size/micro" {
			t.Errorf("issue labels = %q", got)
		}
	})
}

func TestApplyLabelFatalErrors(t *testing.T) {
	t.Run("lookup", func(t *testing.T) {
		c, f := setupLabels(t)
		f.fail = func(r *http.Request) (int, string) { return 500, `{"message":"boom"}` }
		_, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, Label{Name: "size/micro"}, testSizes)
		if err == nil || !strings.Contains(err.Error(), `looking up label "size/micro"`) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("create", func(t *testing.T) {
		c, f := setupLabels(t)
		f.fail = func(r *http.Request) (int, string) {
			if r.Method == "POST" && r.URL.Path == "/repos/acme/widgets/labels" {
				return 403, `{"message":"Resource not accessible by integration"}`
			}
			return 0, ""
		}
		_, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, Label{Name: "size/micro"}, testSizes)
		var ae *APIError
		if err == nil || !strings.Contains(err.Error(), "creating label") || !errors.As(err, &ae) || ae.Status != 403 {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("add to issue", func(t *testing.T) {
		c, f := setupLabels(t)
		f.defined["size/micro"] = Label{Name: "size/micro"}
		f.fail = func(r *http.Request) (int, string) {
			if r.Method == "POST" && r.URL.Path == "/repos/acme/widgets/issues/7/labels" {
				return 403, `{"message":"Resource not accessible by integration"}`
			}
			return 0, ""
		}
		_, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, Label{Name: "size/micro"}, testSizes)
		if err == nil || !strings.Contains(err.Error(), `adding label "size/micro"`) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestApplyLabelRejectsInvalidInput(t *testing.T) {
	c, err := New("https://unused.invalid", token, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ApplyLabel(context.Background(), "acme/widgets", 0, Label{Name: "size/micro"}, nil); err == nil {
		t.Error("issue 0 accepted")
	}
	if _, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, Label{}, nil); err == nil {
		t.Error("empty label name accepted")
	}
	for _, repo := range []string{"", "acme", "acme/", "/widgets", "a/b/c"} {
		if _, err := c.ApplyLabel(context.Background(), repo, 7, Label{Name: "size/micro"}, nil); err == nil {
			t.Errorf("repo %q accepted", repo)
		}
	}
}

func TestApplyLabelRemovesStaleCaseInsensitively(t *testing.T) {
	c, f := setupLabels(t, "SIZE/HUGE")
	notes, err := c.ApplyLabel(context.Background(), "acme/widgets", 7, Label{Name: "size/micro"}, testSizes)
	if err != nil || len(notes) != 0 {
		t.Fatalf("notes=%v err=%v", notes, err)
	}
	if got := strings.Join(f.issueNames(), ","); got != "size/micro" {
		t.Errorf("issue labels = %q, want only size/micro", got)
	}
}
