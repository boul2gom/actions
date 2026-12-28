package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/google/go-github/v60/github"
	"github.com/sethvargo/go-githubactions"
	"golang.org/x/oauth2"
)

// max_compare_files is how many files the compare API returns at most: a full list may be a truncated one.
const max_compare_files = 300

// max_pr_files is the same limit for the files of a pull request.
const max_pr_files = 3000

type filter struct {
	name     string
	patterns []string
}

// push_event is what identifies a push: the workflow file that runs, its branch and the pushed commit.
type push_event struct {
	workflow string
	branch   string
	sha      string
}

func main() {
	a := githubactions.New()

	filters, err := parse_filters(a.GetInput("filters"))
	if err != nil {
		a.Fatalf("🛑 Invalid filters: %v", err)
	}

	action_ctx, err := a.Context()
	if err != nil {
		a.Fatalf("🛑 Failed to read repository context: %v", err)
	}
	owner, repo := action_ctx.Repo()

	ctx := context.Background()
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: a.GetInput("token")})
	gh := github.NewClient(oauth2.NewClient(ctx, ts))

	var files []string
	switch action_ctx.EventName {
	case "pull_request", "pull_request_target":
		files, err = pull_request_files(ctx, gh, owner, repo, event_number(action_ctx.Event))
	case "push":
		files, err = push_files(ctx, gh, owner, repo, push_event{
			workflow: workflow_file(a.Getenv("GITHUB_WORKFLOW_REF")),
			branch:   action_ctx.RefName,
			sha:      action_ctx.SHA,
		})
	default:
		err = fmt.Errorf("the '%s' event has no list of changes", action_ctx.EventName)
	}

	// Running too many jobs is only slow, skipping one hides a failure: without a reliable list, everything runs.
	run_all := err != nil
	if run_all {
		a.Infof("🔍 Everything runs: %v", err)
	} else {
		a.Infof("🔍 %d changed file(s):\n%s", len(files), strings.Join(files, "\n"))
	}

	changed := map[string]string{}
	for _, f := range filters {
		changed[f.name] = fmt.Sprintf("%t", run_all || any_match(f.patterns, files))
		a.Infof("✅ %s: %s", f.name, changed[f.name])
	}

	output, err := json.Marshal(changed)
	if err != nil {
		a.Fatalf("🛑 Failed to write the output: %v", err)
	}
	a.SetOutput("changed", string(output))
}

// parse_filters parses the "name:pattern pattern" lines of the filters input.
func parse_filters(raw string) ([]filter, error) {
	var filters []filter
	for line := range strings.Lines(raw) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		name, patterns, found := strings.Cut(line, ":")
		f := filter{name: strings.TrimSpace(name), patterns: strings.Fields(patterns)}
		if !found || f.name == "" || len(f.patterns) == 0 {
			return nil, fmt.Errorf("expected 'name:pattern pattern', got '%s'", line)
		}
		filters = append(filters, f)
	}

	if len(filters) == 0 {
		return nil, fmt.Errorf("at least one filter is required")
	}
	return filters, nil
}

func any_match(patterns, files []string) bool {
	for _, file := range files {
		if matches(patterns, file) {
			return true
		}
	}
	return false
}

// matches applies the patterns in order, the last one that matches the file decides.
func matches(patterns []string, file string) bool {
	matched := strings.HasPrefix(patterns[0], "!")
	for _, p := range patterns {
		pattern, excluded := strings.CutPrefix(p, "!")
		if pattern_matches(pattern, file) {
			matched = !excluded
		}
	}
	return matched
}

func pattern_matches(pattern, file string) bool {
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(file, pattern)
	}
	if suffix, ok := strings.CutPrefix(pattern, "*"); ok {
		return strings.HasSuffix(file, suffix)
	}
	return file == pattern
}

// pull_request_files lists the files that a pull request changes.
func pull_request_files(ctx context.Context, gh *github.Client, owner, repo string, number int) ([]string, error) {
	var files []*github.CommitFile
	opts := &github.ListOptions{PerPage: 100}
	for {
		page, resp, err := gh.PullRequests.ListFiles(ctx, owner, repo, number, opts)
		if err != nil {
			return nil, fmt.Errorf("list the files of pull request #%d: %w", number, err)
		}
		files = append(files, page...)
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}

	if len(files) >= max_pr_files {
		return nil, fmt.Errorf("pull request #%d changes too many files", number)
	}
	return file_names(files), nil
}

// push_files lists the files changed since the last green run of the workflow on the branch. Comparing with the
// previous commit is not enough: a documentation commit would then turn a broken branch green again.
func push_files(ctx context.Context, gh *github.Client, owner, repo string, event push_event) ([]string, error) {
	base, err := last_green_commit(ctx, gh, owner, repo, event)
	if err != nil {
		return nil, err
	}

	comparison, _, err := gh.Repositories.CompareCommits(ctx, owner, repo, base, event.sha, nil)
	if err != nil {
		return nil, fmt.Errorf("compare %s with %s: %w", base, event.sha, err)
	}
	// After a force push the green commit is not an ancestor, and the comparison misses what was removed.
	if status := comparison.GetStatus(); status != "ahead" && status != "identical" {
		return nil, fmt.Errorf("%s is not an ancestor of %s", base, event.sha)
	}
	if len(comparison.Files) >= max_compare_files {
		return nil, fmt.Errorf("too many files changed since %s", base)
	}
	return file_names(comparison.Files), nil
}

// last_green_commit returns the commit of the last successful run of the workflow on the branch.
func last_green_commit(ctx context.Context, gh *github.Client, owner, repo string, event push_event) (string, error) {
	runs, _, err := gh.Actions.ListWorkflowRunsByFileName(ctx, owner, repo, event.workflow,
		&github.ListWorkflowRunsOptions{
			Branch:      event.branch,
			Status:      "success",
			ListOptions: github.ListOptions{PerPage: 50},
		},
	)
	if err != nil {
		return "", fmt.Errorf("list the runs of %s: %w", event.workflow, err)
	}

	for _, run := range runs.WorkflowRuns {
		// A pull request from a branch with the same name in a fork is listed here too.
		if !strings.HasPrefix(run.GetEvent(), "pull_request") {
			return run.GetHeadSHA(), nil
		}
	}
	return "", fmt.Errorf("no green run of %s on %s yet", event.workflow, event.branch)
}

// file_names returns the paths of the files, with the old and the new path of a renamed one.
func file_names(files []*github.CommitFile) []string {
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.GetFilename())
		if f.GetPreviousFilename() != "" {
			names = append(names, f.GetPreviousFilename())
		}
	}
	return names
}

// workflow_file extracts "ci.yml" from "owner/repo/.github/workflows/ci.yml@refs/heads/main".
func workflow_file(ref string) string {
	file, _, _ := strings.Cut(ref, "@")
	return path.Base(file)
}

// event_number returns the pull request number of the event payload, 0 without one.
func event_number(event map[string]any) int {
	number, _ := event["number"].(float64)
	return int(number)
}
