package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-github/v94/github"
)

func test_client(t *testing.T, routes map[string]string) *github.Client {
	t.Helper()
	mux := http.NewServeMux()
	for route, body := range routes {
		mux.HandleFunc(route, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	gh, err := github.NewClient(github.WithURLs(github.Ptr(server.URL+"/"), nil))
	if err != nil {
		t.Fatal(err)
	}
	return gh
}

func TestParseFilters(t *testing.T) {
	filters, err := parse_filters("\n  rust: !*.md  src/ \n\ne2e:src/\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(filters), "[{rust [!*.md src/]} {e2e [src/]}]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	for _, raw := range []string{"", "rust", "rust:", ":src/"} {
		if _, err := parse_filters(raw); err == nil {
			t.Errorf("%q: expected an error", raw)
		}
	}
}

func TestMatches(t *testing.T) {
	rust := strings.Fields("!*.md !.github/ README.md .github/workflows/ci.yml")
	e2e := strings.Fields("src/ tests/e2e.rs !src/generated/")

	tests := []struct {
		name     string
		patterns []string
		file     string
		want     bool
	}{
		{"excluding list includes the rest", rust, "src/lib.rs", true},
		{"excluded ending", rust, "docs/guide.md", false},
		{"excluded directory", rust, ".github/workflows/release.yml", false},
		{"included again by a later pattern", rust, ".github/workflows/ci.yml", true},
		{"exact path only, not another directory", rust, "docs/README.md", false},
		{"directory", e2e, "src/api/albums.rs", true},
		{"exact path", e2e, "tests/e2e.rs", true},
		{"excluded inside an included directory", e2e, "src/generated/a.rs", false},
		{"unknown file of an including list", e2e, "Cargo.toml", false},
		{"directory name as a prefix of another", e2e, "src2/lib.rs", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matches(tt.patterns, tt.file); got != tt.want {
				t.Errorf("matches(%v, %s) = %t, want %t", tt.patterns, tt.file, got, tt.want)
			}
		})
	}
}

func TestPullRequestFiles(t *testing.T) {
	gh := test_client(t, map[string]string{
		"/repos/o/r/pulls/7/files": `[{"filename":"new.rs","previous_filename":"old.rs"},{"filename":"README.md"}]`,
	})

	files, err := pull_request_files(context.Background(), gh, "o", "r", 7)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fmt.Sprint(files), "[new.rs old.rs README.md]"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestPushFiles(t *testing.T) {
	const runs = `{"workflow_runs":[{"event":"pull_request","head_sha":"fork"},{"event":"push","head_sha":"green"},{"event":"push","head_sha":"older"}]}`
	many := "[" + strings.TrimSuffix(strings.Repeat(`{"filename":"a.rs"},`, max_compare_files), ",") + "]"

	tests := []struct {
		name    string
		runs    string
		compare string
		want    string // Empty: an error, so that everything runs.
	}{
		{"compares with the last green push, not with a fork", runs, `{"status":"ahead","files":[{"filename":"src/lib.rs"}]}`, "[src/lib.rs]"},
		{"same commit as the green run", runs, `{"status":"identical","files":[]}`, "[]"},
		{"force push", runs, `{"status":"diverged","files":[{"filename":"README.md"}]}`, ""},
		{"truncated list", runs, `{"status":"ahead","files":` + many + `}`, ""},
		{"no green run", `{"workflow_runs":[]}`, `{"status":"ahead","files":[]}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gh := test_client(t, map[string]string{
				"/repos/o/r/actions/workflows/ci.yml/runs": tt.runs,
				"/repos/o/r/compare/green...head":          tt.compare,
			})

			files, err := push_files(context.Background(), gh, "o", "r", push_event{"ci.yml", "main", "head"})
			if tt.want == "" {
				if err == nil {
					t.Errorf("got %v, want an error", files)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprint(files); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestWorkflowFile(t *testing.T) {
	if got := workflow_file("o/r/.github/workflows/ci.yml@refs/heads/main"); got != "ci.yml" {
		t.Errorf("got %s, want ci.yml", got)
	}
}
