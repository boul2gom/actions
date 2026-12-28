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

func TestClassifyFollowsTheCommitPrefix(t *testing.T) {
	tests := []struct {
		author  string
		message string
		want    kind
	}{
		// Real commits that a published release note put in the wrong section.
		{"boul2gom", "fix(models)!: send empty lists in update requests", breaking},
		{"WrongTwo", "feat(models)!: redact secrets in Debug output with Redact<T> (#84)", breaking},
		{"boul2gom", "test(e2e): cover the correctness fixes against a real server", maintenance},
		{"boul2gom", "docs: add the compatibility table", documentation},
		{"boul2gom", "ci: enforce x.y.z Cargo versions, align with Cargo.lock, and drop workflow cargo update", maintenance},
		{"boul2gom", "build: pin the Rust toolchain", maintenance},
		{"boul2gom", "chore: ignore CodeGraph index directory", maintenance},
		{"boul2gom", "✨ Support native audio-only downloads, RAII temp cleanup, and monotonic progress (to solve #378)", feature},
		{"boul2gom", "🔧 Migrate dependency updates from Dependabot to Renovate", maintenance},
		{"renovate[bot]", "🦀 [Rust Crates]: migrate Renovate config (#431)", dependency},

		{"boul2gom", "feat(uploads): support Immich's resumable upload routes", feature},
		{"bakatrouble", "fix(proxy): send HTTPS through ProxyType::Http proxies (#439)", bug_fix},
		{"boul2gom", "perf: check and upload bulk files in batches", performance},
		{"boul2gom", "refactor(xtask): read both OpenAPI null notations", refactor},
		{"boul2gom", "Feat: Make cache an optional feature (#42)", feature},

		// The scope says that the users of the project do not see it.
		{"boul2gom", "fix(ci): stop the cache from growing", maintenance},
		{"boul2gom", "perf(ci): run the tests once", maintenance},

		{"boul2gom", "fix(deps): update url to 2.5.9 (RUSTSEC-2026-0592)", dependency},
		{"boul2gom", "chore(deps)!: drop the old TLS backend", breaking},
		// A major version of a dependency says nothing about the project itself.
		{"renovate[bot]", "chore(deps)!: major update serde-saphyr from 2.1.1 to 3.0.0 (#46)", dependency},
		{"dependabot[bot]", "🔌 [Github Actions] Bump the codeql-actions group with 2 updates (#386)", dependency},

		{"boul2gom", "refactor: rename the builders\n\nBREAKING CHANGE: `Client::new` is now `Client::connect`.", breaking},
		{"boul2gom", "docs: explain what a BREAKING CHANGE is", documentation},

		// Without a type: the emoji, then the first word.
		{"boul2gom", "🐛 Fix 403 Forbidden on stream downloads", bug_fix},
		{"boul2gom", "⚡️ Improve media-seek formats parsers", performance},
		{"boul2gom", "🔌 Fix gpg signing in versions-dropdown action", bug_fix},
		{"someone", "Add live fragment streaming support (#131)", feature},
		{"someone", "Handle empty title", other},
		{"someone", "Address the prefix: update the error", other},
		{"someone", "Never add a trailing slash", other},
		{"someone", "", other},
		{"someone", "🔌", other},
	}
	for _, tt := range tests {
		t.Run(tt.message, func(t *testing.T) {
			if got := classify(tt.author, tt.message); got != tt.want {
				t.Errorf("got %s, want %s", titles[got], titles[tt.want])
			}
		})
	}
}

func TestShouldSkipOnlyDropsReleaseAndBotCommits(t *testing.T) {
	for message, want := range map[string]bool{
		"🔖 v2.11.3":              true,
		"🚧 v2.0.1":               true,
		"chore: release v3.1.1":  true,
		"chore: release v10.0.0": true,
		"💄 Format code and update Cargo.lock [skip ci]": true,
		"feat: support v4.0.1":                          false,
		"fix: parse v1.2.3 tags":                        false,
	} {
		if got := should_skip(message); got != want {
			t.Errorf("%q: got %t, want %t", message, got, want)
		}
	}
}

func TestNotesListEachSectionOnceAndIgnoreMergeCommits(t *testing.T) {
	var commits []*github.RepositoryCommit
	for i, message := range []string{"chore: tidy", "Merge branch 'develop' into develop", "fix: second", "fix: first", "feat!: new API"} {
		commit := &github.RepositoryCommit{
			SHA:     github.Ptr(fmt.Sprintf("%07d", i)),
			Author:  &github.User{Login: github.Ptr("me")},
			Commit:  &github.Commit{Message: &message},
			Parents: []*github.Commit{{}},
		}
		if i == 1 {
			commit.Parents = append(commit.Parents, &github.Commit{})
		}
		commits = append(commits, commit)
	}

	cats, _ := classify_commits(context.Background(), nil, nil, "o", "r", commits, nil)
	var sb strings.Builder
	write_categories(&sb, cats)

	want := `⚠️ Breaking Changes
- feat!: new API — by @me (0000004)

🐛 Bug Fixes
- fix: second — by @me (0000002)
- fix: first — by @me (0000003)

🔧 Maintenance
- chore: tidy — by @me (0000000)

`
	if sb.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", sb.String(), want)
	}
}
