package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-github/v94/github"
)

// Two release lines. v2.0.1 is the version being released: its tags already exist and do not count.
func test_client(t *testing.T) *github.Client {
	t.Helper()
	branches := map[string]string{
		"main":     `[{"sha":"m2"},{"sha":"m1"},{"sha":"t300"},{"sha":"t200"}]`,
		"old":      `[{"sha":"o1"},{"sha":"t201"},{"sha":"t200"}]`,
		"released": `[{"sha":"t201"},{"sha":"t200"}]`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/tags", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"name":"v3.0.0","commit":{"sha":"t300"}},{"name":"v2.0.1","commit":{"sha":"t201"}},{"name":"models-v2.0.1","commit":{"sha":"t201"}},{"name":"v2.0.0","commit":{"sha":"t200"}}]`)
	})
	mux.HandleFunc("/repos/o/r/commits", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, branches[r.URL.Query().Get("sha")])
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	gh, err := github.NewClient(github.WithURLs(github.Ptr(server.URL+"/"), nil))
	if err != nil {
		t.Fatal(err)
	}
	return gh
}

func TestBranchCommitsStopAtThePreviousTagOfThatBranch(t *testing.T) {
	gh := test_client(t)

	for branch, want := range map[string]string{"main": "[m2 m1]", "old": "[o1 t201]", "released": "[t201]"} {
		commits, err := list_branch_commits(context.Background(), gh, "o", "r", branch, "2.0.1")
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, c := range commits {
			got = append(got, c.GetSHA())
		}
		if fmt.Sprint(got) != want {
			t.Errorf("%s: got %v, want %s", branch, got, want)
		}
	}
}
