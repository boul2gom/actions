package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/go-github/v94/github"
	"github.com/sethvargo/go-githubactions"
)

// sub_project describes a named sub-project identified by its path prefix.
type sub_project struct {
	name   string
	prefix string
}

// kind is the section of the release notes a commit goes to.
type kind int

const (
	breaking kind = iota
	feature
	bug_fix
	performance
	refactor
	documentation
	dependency
	maintenance
	other
)

// titles holds the title of each kind, in the order of the release notes.
var titles = [...]string{
	breaking:      "⚠️ Breaking Changes",
	feature:       "✨ Features",
	bug_fix:       "🐛 Bug Fixes",
	performance:   "⚡ Performance",
	refactor:      "💄 Refactors",
	documentation: "📝 Documentation",
	dependency:    "📦 Dependency Updates",
	maintenance:   "🔧 Maintenance",
	other:         "📌 Other Changes",
}

// categories groups commits by kind for one project section.
type categories [len(titles)][]string

func main() {
	a := githubactions.New()

	token := a.GetInput("token")
	version := a.GetInput("version")
	sub_projects_raw := a.GetInput("sub_projects")

	sub_projects := parse_sub_projects(sub_projects_raw)

	ctx := context.Background()
	gh, err := github.NewClient(github.WithAuthToken(token))
	if err != nil {
		a.Fatalf("🛑 Failed to create the GitHub client: %v", err)
	}

	action_ctx, err := a.Context()
	if err != nil {
		a.Fatalf("🛑 Failed to read repository context: %v", err)
	}

	owner, repo := action_ctx.Repo()
	var commits []*github.RepositoryCommit
	if branch := a.GetInput("branch"); branch != "" {
		a.Infof("📝 Generating release notes for branch %s...", branch)
		commits, err = list_branch_commits(ctx, gh, owner, repo, branch, version)
	} else {
		reference_date := find_reference_date(ctx, a, gh, owner, repo)
		a.Infof("📝 Generating release notes since %s...", reference_date.Format(time.RFC3339))
		commits, err = list_commits_since(ctx, gh, owner, repo, reference_date)
	}
	if err != nil {
		a.Fatalf("🛑 Failed to list commits: %v", err)
	}

	main_cats, sub_cats := classify_commits(ctx, a, gh, owner, repo, commits, sub_projects)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("## 🚀 Release v%s\n\n", version))
	write_categories(&sb, main_cats)

	for i, sp := range sub_projects {
		cats := sub_cats[i]
		if is_empty(cats) {
			continue
		}
		sb.WriteString(fmt.Sprintf("---\n\n### 📦 %s\n\n", sp.name))
		write_categories(&sb, cats)
	}

	for k, title := range titles {
		a.Infof("%s: %d (main)", title, len(main_cats[k]))
	}

	a.SetOutput("release_notes", sb.String())
}

// parse_sub_projects parses newline-separated "name:path_prefix" entries.
func parse_sub_projects(raw string) []sub_project {
	var result []sub_project
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		prefix := strings.TrimSpace(line[idx+1:])
		if name == "" || prefix == "" {
			continue
		}
		result = append(result, sub_project{name: name, prefix: prefix})
	}
	return result
}

// find_reference_date returns the date of the previous tag (second-most-recent).
func find_reference_date(ctx context.Context, a *githubactions.Action, gh *github.Client, owner, repo string) time.Time {
	reference_date := time.Unix(0, 0)

	tags, _, err := gh.Repositories.ListTags(ctx, owner, repo, &github.ListOptions{PerPage: 2})
	if err != nil {
		a.Warningf("Failed to list tags, using epoch as reference date: %v", err)
		return reference_date
	}

	idx := 1
	if len(tags) < 2 {
		idx = 0
	}

	if len(tags) > idx {
		tag := tags[idx]
		commit, _, err := gh.Repositories.GetCommit(ctx, owner, repo, tag.GetCommit().GetSHA(), nil)
		if err == nil {
			tag_date := commit.GetCommit().GetCommitter().GetDate().Time
			a.Infof("🔖 Previous tag found: %s (%s)", tag.GetName(), tag_date.Format(time.RFC3339))
			reference_date = tag_date
		}
	}

	releases, _, err := gh.Repositories.ListReleases(ctx, owner, repo, &github.ListOptions{PerPage: 1})
	if err == nil && len(releases) > 0 {
		release_date := releases[0].GetCreatedAt().Time
		if release_date.After(reference_date) {
			reference_date = release_date
		}
	}

	return reference_date
}

// list_commits_since returns all commits pushed after the given date, fetching all pages.
func list_commits_since(ctx context.Context, gh *github.Client, owner, repo string, since time.Time) ([]*github.RepositoryCommit, error) {
	var all []*github.RepositoryCommit

	opts := &github.CommitsListOptions{
		Since:       since,
		ListOptions: github.ListOptions{PerPage: 100},
	}

	for {
		commits, resp, err := gh.Repositories.ListCommits(ctx, owner, repo, opts)
		if err != nil {
			return nil, err
		}

		all = append(all, commits...)

		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}

	return all, nil
}

// list_branch_commits returns the commits of a branch, newest first, down to its previous tag.
func list_branch_commits(ctx context.Context, gh *github.Client, owner, repo, branch, version string) ([]*github.RepositoryCommit, error) {
	tagged := make(map[string]bool)
	tag_opts := &github.ListOptions{PerPage: 100}
	for {
		tags, resp, err := gh.Repositories.ListTags(ctx, owner, repo, tag_opts)
		if err != nil {
			return nil, err
		}
		for _, tag := range tags {
			// The tags of the version being released already exist.
			if !strings.HasSuffix(tag.GetName(), "v"+version) {
				tagged[tag.GetCommit().GetSHA()] = true
			}
		}
		if resp.NextPage == 0 {
			break
		}
		tag_opts.Page = resp.NextPage
	}

	var commits []*github.RepositoryCommit
	opts := &github.CommitsListOptions{SHA: branch, ListOptions: github.ListOptions{PerPage: 100}}
	for {
		page, resp, err := gh.Repositories.ListCommits(ctx, owner, repo, opts)
		if err != nil {
			return nil, err
		}
		for _, c := range page {
			if tagged[c.GetSHA()] {
				return commits, nil
			}
			commits = append(commits, c)
		}
		if resp.NextPage == 0 {
			return commits, nil
		}
		opts.Page = resp.NextPage
	}
}

// classify_commits splits commits between the main section and each sub-project section.
// A commit goes into a sub-project section if ALL its changed files fall under that prefix.
// Otherwise it goes into the main section.
func classify_commits(ctx context.Context, a *githubactions.Action, gh *github.Client, owner, repo string, commits []*github.RepositoryCommit, sub_projects []sub_project) (categories, []categories) {
	sub_cats := make([]categories, len(sub_projects))
	var main_cats categories

	for _, c := range commits {
		message := first_line(c.GetCommit().GetMessage())

		// The commits that a merge brings are in the list too.
		if should_skip(message) || len(c.Parents) > 1 {
			continue
		}

		entry := build_entry(c, message)

		// Determine which section this commit belongs to.
		target := -1 // -1 = main section
		if len(sub_projects) > 0 {
			files := commit_files(ctx, a, gh, owner, repo, c.GetSHA())
			if len(files) > 0 {
				for i, sp := range sub_projects {
					if all_under_prefix(files, sp.prefix) {
						target = i
						break
					}
				}
			}
		}

		var cats *categories
		if target >= 0 {
			cats = &sub_cats[target]
		} else {
			cats = &main_cats
		}

		k := classify(commit_author(c), c.GetCommit().GetMessage())
		cats[k] = append(cats[k], entry)
	}

	return main_cats, sub_cats
}

// kinds maps the type of a conventional commit, or the first word or emoji of any other message.
var kinds = map[string]kind{
	"feat": feature, "add": feature, "✨": feature,
	"fix": bug_fix, "🐛": bug_fix, "🚑": bug_fix,
	"perf": performance, "⚡": performance,
	"refactor": refactor, "style": refactor, "💄": refactor, "🎨": refactor, "♻": refactor,
	"docs": documentation, "📝": documentation, "📚": documentation,
	"bump": dependency, "📌": dependency,
	"build": maintenance, "chore": maintenance, "ci": maintenance, "test": maintenance, "🔧": maintenance, "🧪": maintenance,
}

// internal_scopes are the scopes that the users of the project do not see.
var internal_scopes = map[string]bool{"ci": true, "e2e": true, "release": true, "test": true, "tests": true}

var (
	conventional    = regexp.MustCompile(`^([A-Za-z]+)(?:\(([^)]*)\))?(!)?:`)
	breaking_footer = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE:`)
	release_commit  = regexp.MustCompile(`^\W*(chore: release )?v\d+\.\d+\.\d+\S*$`)
)

// classify returns the section of a commit. Only the prefix counts: the words of a description say
// nothing reliable about its kind.
func classify(author, message string) kind {
	if author == "renovate[bot]" || author == "dependabot[bot]" {
		return dependency
	}

	prefix := conventional.FindStringSubmatch(message)
	if breaking_footer.MatchString(message) || prefix != nil && prefix[3] == "!" {
		return breaking
	}
	if prefix != nil {
		scope := strings.ToLower(prefix[2])
		if scope == "deps" {
			return dependency
		}
		if internal_scopes[scope] {
			return maintenance
		}
		if k, ok := kinds[strings.ToLower(prefix[1])]; ok {
			return k
		}
		return other
	}

	text := strings.ToLower(first_line(message))
	// Some emojis carry an invisible variation selector.
	if k, ok := kinds[strings.TrimSuffix(first_word(text), "\ufe0f")]; ok {
		return k
	}
	after_emoji := strings.TrimLeftFunc(text, func(r rune) bool { return !unicode.IsLetter(r) })
	if k, ok := kinds[first_word(after_emoji)]; ok {
		return k
	}
	return other
}

// first_word returns the text up to the first space.
func first_word(s string) string {
	word, _, _ := strings.Cut(s, " ")
	return word
}

// should_skip returns true for release and bot commits.
func should_skip(message string) bool {
	return strings.HasPrefix(message, "🔖") || strings.Contains(message, "[skip ci]") || release_commit.MatchString(message)
}

// all_under_prefix returns true if every file in files starts with prefix.
func all_under_prefix(files []string, prefix string) bool {
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if !strings.HasPrefix(f, prefix) {
			return false
		}
	}
	return true
}

// commit_files returns the list of files changed by a commit via the GitHub API.
func commit_files(ctx context.Context, a *githubactions.Action, gh *github.Client, owner, repo, sha string) []string {
	detail, _, err := gh.Repositories.GetCommit(ctx, owner, repo, sha, nil)
	if err != nil {
		a.Warningf("Failed to fetch files for commit %s: %v", sha[:7], err)
		return nil
	}

	files := make([]string, 0, len(detail.Files))
	for _, f := range detail.Files {
		files = append(files, f.GetFilename())
	}
	return files
}

// build_entry formats a single commit as a release notes bullet entry.
func build_entry(c *github.RepositoryCommit, message string) string {
	author := commit_author(c)
	sha := c.GetSHA()
	pr_number := extract_pr_number(message)

	if pr_number != "" {
		return fmt.Sprintf("%s — by @%s in #%s (%s)", message, author, pr_number, sha[:7])
	}
	return fmt.Sprintf("%s — by @%s (%s)", message, author, sha[:7])
}

// write_categories appends all non-empty category sections to the builder.
func write_categories(sb *strings.Builder, cats categories) {
	for k, title := range titles {
		if len(cats[k]) == 0 {
			continue
		}
		sb.WriteString(title + "\n")
		for _, e := range cats[k] {
			sb.WriteString("- " + e + "\n")
		}
		sb.WriteString("\n")
	}
}

// is_empty returns true if all category slices are empty.
func is_empty(cats categories) bool {
	for _, entries := range cats {
		if len(entries) > 0 {
			return false
		}
	}
	return true
}

// extract_pr_number returns the PR number from "Fix foo (#123)" style messages, or "".
func extract_pr_number(msg string) string {
	start := strings.LastIndex(msg, "(#")
	if start < 0 {
		return ""
	}
	end := strings.Index(msg[start:], ")")
	if end < 0 {
		return ""
	}
	return msg[start+2 : start+end]
}

// commit_author returns the GitHub login or fallback name for a commit.
func commit_author(c *github.RepositoryCommit) string {
	if c.Author != nil && c.Author.GetLogin() != "" {
		return c.Author.GetLogin()
	}
	return c.GetCommit().GetAuthor().GetName()
}

// first_line returns only the first line of a multi-line string.
func first_line(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}
