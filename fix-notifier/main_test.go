package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/go-github/v94/github"
	"github.com/sethvargo/go-githubactions"
)

func TestNotifyAndCloseCommentsThenClosesTheIssue(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, r.Method+" "+r.URL.Path+" "+string(body))
		io.WriteString(w, "{}")
	}))
	t.Cleanup(server.Close)
	gh, err := github.NewClient(github.WithURLs(github.Ptr(server.URL+"/"), nil))
	if err != nil {
		t.Fatal(err)
	}

	action := githubactions.New(githubactions.WithWriter(io.Discard))
	if err := notify_and_close(context.Background(), action, gh, "o", "r", 7, "0123456789"); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"POST /repos/o/r/issues/7/comments {\"body\":\"This issue has been fixed in commit 0123456 (`0123456789`).\"}\n",
		`PATCH /repos/o/r/issues/7 {"state":"closed","state_reason":"completed"}` + "\n",
	}
	if !slices.Equal(requests, want) {
		t.Errorf("got %q, want %q", requests, want)
	}
}
