package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-github/v94/github"
)

func TestLastRunIgnoresPullRequestsFromForks(t *testing.T) {
	tests := []struct {
		name string
		runs string
		want int64
	}{
		{"fork branch with the same name", `[{"id":3,"event":"pull_request"},{"id":2,"event":"push"},{"id":1,"event":"push"}]`, 2},
		{"only pull requests", `[{"id":3,"event":"pull_request"}]`, 0},
		{"no run", `[]`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"workflow_runs":%s}`, tt.runs)
			}))
			t.Cleanup(server.Close)
			gh, err := github.NewClient(github.WithURLs(github.Ptr(server.URL+"/"), nil))
			if err != nil {
				t.Fatal(err)
			}

			run, err := last_run(context.Background(), gh, "o", "r", "ci.yml", "main")
			if err != nil {
				t.Fatal(err)
			}
			if got := run.GetID(); got != tt.want {
				t.Errorf("got run %d, want %d", got, tt.want)
			}
		})
	}
}
