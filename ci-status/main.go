package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/go-github/v60/github"
	"github.com/sethvargo/go-githubactions"
	"golang.org/x/oauth2"
)

func main() {
	a := githubactions.New()

	token := a.GetInput("token")
	branch := a.GetInput("branch")
	workflow := a.GetInput("workflow_id")

	a.Infof("🔍 Checking last run of workflow '%s' on branch '%s'...", workflow, branch)

	ctx := context.Background()
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	gh := github.NewClient(oauth2.NewClient(ctx, ts))

	owner, repo, err := owner_repo(a)
	if err != nil {
		a.Fatalf("🛑 Failed to read repository context: %v", err)
	}

	run, err := last_run(ctx, gh, owner, repo, workflow, branch)
	if err != nil {
		a.Fatalf("🛑 Failed to list workflow runs: %v", err)
	}

	if run == nil {
		a.Warningf("⚠️ No runs found for workflow '%s' on branch '%s'", workflow, branch)
		a.SetOutput("ci_success", "false")
		return
	}

	conclusion := run.GetConclusion()

	a.Infof("✅ Last run #%d — conclusion: %s", run.GetRunNumber(), conclusion)
	a.SetOutput("ci_success", fmt.Sprintf("%t", conclusion == "success"))
}

// last_run returns the most recent run of the workflow on the branch, nil without one.
func last_run(ctx context.Context, gh *github.Client, owner, repo, workflow, branch string) (*github.WorkflowRun, error) {
	runs, _, err := gh.Actions.ListWorkflowRunsByFileName(ctx, owner, repo, workflow,
		&github.ListWorkflowRunsOptions{
			Branch:      branch,
			ListOptions: github.ListOptions{PerPage: 50},
		},
	)
	if err != nil {
		return nil, err
	}

	for _, run := range runs.WorkflowRuns {
		// A pull request from a branch with the same name in a fork is listed here too.
		if !strings.HasPrefix(run.GetEvent(), "pull_request") {
			return run, nil
		}
	}
	return nil, nil
}

// owner_repo returns the owner and repository name from the GitHub Actions context.
func owner_repo(a *githubactions.Action) (string, string, error) {
	ctx, err := a.Context()
	if err != nil {
		return "", "", err
	}

	owner, repo := ctx.Repo()
	return owner, repo, nil
}
