package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/go-github/v94/github"
)

func TestEnsureLabelsExistOnlyCreatesTheMissingOnes(t *testing.T) {
	var created []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, `[{"name":"known"}]`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		created = append(created, r.Method+" "+r.URL.Path+" "+string(body))
		io.WriteString(w, "{}")
	}))
	t.Cleanup(server.Close)
	gh, err := github.NewClient(github.WithURLs(github.Ptr(server.URL+"/"), nil))
	if err != nil {
		t.Fatal(err)
	}

	defs := map[string]LabelType{"mine": {color: "ff0000", description: "My label"}}
	names := []string{"known", "mine", "no-definition"}
	if err := ensure_labels_exist(context.Background(), gh, "o", "r", names, defs); err != nil {
		t.Fatal(err)
	}

	want := []string{
		`POST /repos/o/r/labels {"name":"mine","color":"ff0000","description":"My label"}` + "\n",
		`POST /repos/o/r/labels {"name":"no-definition","color":"ededed","description":""}` + "\n",
	}
	if !slices.Equal(created, want) {
		t.Errorf("got %q, want %q", created, want)
	}
}
