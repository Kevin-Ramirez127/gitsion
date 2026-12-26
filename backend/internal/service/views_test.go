package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gitsion/backend/internal/model"
)

func testTime(day int, hour int) time.Time {
	return time.Date(2026, 2, day, hour, 0, 0, 0, time.UTC)
}

func seedViewRepos(t *testing.T, st *fakeStore, repos ...model.Repository) {
	t.Helper()
	for i := range repos {
		repo := repos[i]
		repo.Visibility = "public"
		repo.Owner.LoginKey = repo.Owner.Login
		if err := st.Create(context.Background(), &repo); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFeedAggregatesFiltersAndPaginates(t *testing.T) {
	st := newFakeStore()
	alice := model.User{Login: "alice", AvatarURL: "https://avatars.example/alice", HTMLURL: "https://github.com/alice"}
	maintainer := model.User{Login: "maintainer", AvatarURL: "https://avatars.example/maintainer", HTMLURL: "https://github.com/maintainer"}
	mergedAt := testTime(4, 0)
	closedAt := testTime(3, 0)
	openedAt := testTime(5, 0)
	repo := model.Repository{
		FullName: "acme/widget",
		Name:     "widget",
		Owner:    model.Owner{Login: "acme", AvatarURL: "https://avatars.example/acme"},
		HTMLURL:  "https://github.com/acme/widget",
		Issues: []model.Issue{
			{Number: 1, Title: "bug", State: "open", Author: alice, HTMLURL: "/issues/1", Labels: []string{"bug", "ui"}, CreatedAt: testTime(1, 0), UpdatedAt: testTime(2, 0)},
			{Number: 2, Title: "fresh", State: "open", Author: alice, HTMLURL: "/issues/2", Labels: []string{"bug"}, CreatedAt: openedAt, UpdatedAt: openedAt.Add(time.Second)},
			{Number: 3, Title: "done", State: "closed", Author: alice, HTMLURL: "/issues/3", Labels: []string{"closed-only"}, CreatedAt: testTime(1, 0), UpdatedAt: testTime(2, 0)},
		},
		PullRequests: []model.PullRequest{
			{Number: 3, Title: "Merged", State: "merged", Author: alice, MergedBy: &maintainer, HTMLURL: "/pull/3", CreatedAt: testTime(1, 0), UpdatedAt: testTime(4, 0), MergedAt: &mergedAt},
			{Number: 2, Title: "Unknown merge", State: "merged", Author: alice, HTMLURL: "/pull/2", CreatedAt: testTime(1, 0), UpdatedAt: testTime(3, 0), MergedAt: &closedAt},
			{Number: 1, Title: "Open PR", State: "open", Author: alice, HTMLURL: "/pull/1", CreatedAt: testTime(1, 0), UpdatedAt: testTime(2, 0)},
		},
		Contributors: []model.User{{Login: "carlos"}},
		LastSyncedAt: testTime(4, 0),
	}
	seedViewRepos(t, st, repo)
	tr := newTestTracker(st, newFakeGitHub())

	result, err := tr.Feed(context.Background(), FeedQuery{Owner: "Acme", Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if result.AllActivityCount != 5 || result.FilteredCount != 5 {
		t.Fatalf("activities = %d/%d, want 5/5", result.FilteredCount, result.AllActivityCount)
	}
	if result.KindCounts.Issue != 2 || result.KindCounts.Pull != 3 || result.KindCounts.Push != 0 {
		t.Fatalf("kind counts = %+v", result.KindCounts)
	}
	if result.OpenIssues != 2 || result.ReposWithOpenPR != 1 || result.OwnerRepos != 1 || result.MatchedRepos != 1 {
		t.Fatalf("stats = %+v", result)
	}
	if len(result.Labels) != 2 || result.Labels[0].Label != "bug" || result.Labels[0].Count != 2 || result.Labels[1].Label != "ui" || result.Labels[1].Count != 1 {
		t.Fatalf("labels = %+v", result.Labels)
	}
	if result.Activities[0].Title != "fresh" || result.Activities[0].Actor == nil || result.Activities[0].Actor.Login != "alice" {
		t.Fatalf("newest activity = %+v", result.Activities[0])
	}

	merged, err := tr.Feed(context.Background(), FeedQuery{Kinds: []string{"pull"}, Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if merged.FilteredCount != 3 || merged.AllActivityCount != 5 || merged.KindCounts.Issue != 2 {
		t.Fatalf("kind filter = %+v", merged)
	}
	if merged.Activities[0].Actor == nil || merged.Activities[0].Actor.Login != "maintainer" {
		t.Fatalf("merged actor = %+v", merged.Activities[0].Actor)
	}
	if merged.Activities[1].Actor != nil {
		t.Fatalf("unknown merge should not have an actor: %+v", merged.Activities[1].Actor)
	}

	labeled, err := tr.Feed(context.Background(), FeedQuery{Labels: []string{"ui", "missing"}, Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if labeled.FilteredCount != 1 || labeled.Activities[0].Number != 1 {
		t.Fatalf("label filter = %+v", labeled)
	}
	if len(labeled.SelectedLabels) != 1 || labeled.SelectedLabels[0] != "ui" {
		t.Fatalf("selected labels = %+v", labeled.SelectedLabels)
	}

	searched, err := tr.Feed(context.Background(), FeedQuery{Query: "carlos", Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if searched.MatchedRepos != 1 || searched.FilteredCount != 5 {
		t.Fatalf("contributor search = %+v", searched)
	}
}

func TestFeedPaginationPages(t *testing.T) {
	st := newFakeStore()
	repo := model.Repository{FullName: "acme/busy", Name: "busy", Owner: model.Owner{Login: "acme"}, HTMLURL: "https://github.com/acme/busy"}
	for i := 1; i <= 120; i++ {
		repo.Pushes = append(repo.Pushes, model.Push{
			ID: int64(i), Actor: model.User{Login: "alice"}, Ref: "refs/heads/main",
			Before: "1", After: fmt.Sprintf("%040d", i), Timestamp: testTime(1, 0).Add(time.Duration(i) * time.Minute),
		})
	}
	seedViewRepos(t, st, repo)
	tr := newTestTracker(st, newFakeGitHub())

	first, err := tr.Feed(context.Background(), FeedQuery{Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Page != 1 || first.PageCount != 2 || len(first.Activities) != 100 || first.FilteredCount != 120 {
		t.Fatalf("first page = page %d/%d len %d filtered %d", first.Page, first.PageCount, len(first.Activities), first.FilteredCount)
	}
	second, err := tr.Feed(context.Background(), FeedQuery{Page: 2, Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Page != 2 || len(second.Activities) != 20 || second.Activities[0].ID == first.Activities[0].ID {
		t.Fatalf("second page = page %d len %d", second.Page, len(second.Activities))
	}
	clamped, err := tr.Feed(context.Background(), FeedQuery{Page: 99, Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if clamped.Page != 2 || len(clamped.Activities) != 20 {
		t.Fatalf("clamped page = %d len %d", clamped.Page, len(clamped.Activities))
	}
}

func TestFeedPeriodRankingAndRepositoryFilter(t *testing.T) {
	now := time.Now().UTC()
	push := func(id int, age time.Duration) model.Push {
		return model.Push{
			ID: int64(id), Actor: model.User{Login: "alice"}, Ref: "refs/heads/main",
			Before: "1", After: fmt.Sprintf("%040d", id), Timestamp: now.Add(-age),
		}
	}
	st := newFakeStore()
	seedViewRepos(t, st,
		model.Repository{
			FullName: "acme/widget", Name: "widget", Owner: model.Owner{Login: "acme"},
			HTMLURL: "https://github.com/acme/widget",
			Pushes: []model.Push{
				push(1, time.Hour), push(2, 2*time.Hour), push(3, 40*24*time.Hour),
			},
		},
		model.Repository{
			FullName: "acme/other", Name: "other", Owner: model.Owner{Login: "acme"},
			HTMLURL: "https://github.com/acme/other",
			Pushes:  []model.Push{push(4, 3*time.Hour), push(5, 20*24*time.Hour)},
		},
	)
	tr := newTestTracker(st, newFakeGitHub())

	week, err := tr.Feed(context.Background(), FeedQuery{Period: "7d"})
	if err != nil {
		t.Fatal(err)
	}
	if week.AllActivityCount != 3 || week.FilteredCount != 3 {
		t.Fatalf("7d activities = %d/%d, want 3/3", week.FilteredCount, week.AllActivityCount)
	}
	if len(week.Ranking) != 2 || week.Ranking[0] != (RepositoryRanking{FullName: "acme/widget", Count: 2}) ||
		week.Ranking[1] != (RepositoryRanking{FullName: "acme/other", Count: 1}) {
		t.Fatalf("7d ranking = %+v", week.Ranking)
	}

	month, err := tr.Feed(context.Background(), FeedQuery{Period: "30d"})
	if err != nil {
		t.Fatal(err)
	}
	if month.AllActivityCount != 4 {
		t.Fatalf("30d activities = %d, want 4", month.AllActivityCount)
	}
	all, err := tr.Feed(context.Background(), FeedQuery{Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if all.AllActivityCount != 5 {
		t.Fatalf("all activities = %d, want 5", all.AllActivityCount)
	}

	selected, err := tr.Feed(context.Background(), FeedQuery{Period: "7d", Repo: "ACME/WIDGET"})
	if err != nil {
		t.Fatal(err)
	}
	if selected.AllActivityCount != 2 || selected.FilteredCount != 2 || selected.SearchedRepos != 1 ||
		selected.SelectedRepository != "acme/widget" {
		t.Fatalf("repository filter = %+v", selected)
	}
	if len(selected.Ranking) != 2 || selected.Ranking[0].Count != 2 {
		t.Fatalf("ranking should stay across repositories: %+v", selected.Ranking)
	}
	missing, err := tr.Feed(context.Background(), FeedQuery{Period: "all", Repo: "acme/missing"})
	if err != nil {
		t.Fatal(err)
	}
	if missing.SearchedRepos != 0 || missing.SelectedRepository != "acme/missing" || missing.AllActivityCount != 0 {
		t.Fatalf("missing repository = %+v", missing)
	}
}

func TestIssuesFilteringAndPagination(t *testing.T) {
	st := newFakeStore()
	author := model.User{Login: "alice"}
	repo := model.Repository{FullName: "acme/widget", Name: "widget", Owner: model.Owner{Login: "acme"}}
	for i := 1; i <= 15; i++ {
		state := "open"
		if i%3 == 0 {
			state = "closed"
		}
		closedAt := testTime(2, 0)
		issue := model.Issue{Number: i, Title: fmt.Sprintf("issue %d", i), State: state, Author: author, Labels: []string{"bug"}, CreatedAt: testTime(1, 0), UpdatedAt: testTime(1, 0).Add(time.Duration(i) * time.Hour)}
		if state == "closed" {
			issue.ClosedAt = &closedAt
		}
		repo.Issues = append(repo.Issues, issue)
	}
	seedViewRepos(t, st, repo)
	tr := newTestTracker(st, newFakeGitHub())

	result, err := tr.Issues(context.Background(), IssuesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if result.AllIssueCount != 15 || result.OpenCount != 10 || result.ClosedCount != 5 {
		t.Fatalf("counts = %+v", result)
	}
	if len(result.Open) != 10 || len(result.Closed) != 5 || result.OpenPageCount != 1 || result.ClosedPageCount != 1 {
		t.Fatalf("page slices = open %d closed %d", len(result.Open), len(result.Closed))
	}
	if result.TagCounts[0].Tag != "bug" || result.TagCounts[0].Count != 15 {
		t.Fatalf("tag counts = %+v", result.TagCounts)
	}

	closedOnly, err := tr.Issues(context.Background(), IssuesQuery{States: []string{"closed"}})
	if err != nil {
		t.Fatal(err)
	}
	if closedOnly.FilteredCount != 5 || closedOnly.StateScopedCount != 5 || closedOnly.StateCounts.Open != 10 {
		t.Fatalf("state filter = %+v", closedOnly)
	}
	if len(closedOnly.Open) != 0 || closedOnly.StateCounts.Closed != 5 {
		t.Fatalf("closed filter = %+v", closedOnly)
	}

	unknownTag, err := tr.Issues(context.Background(), IssuesQuery{Tags: []string{"nope"}})
	if err != nil {
		t.Fatal(err)
	}
	if unknownTag.FilteredCount != 15 || len(unknownTag.SelectedTags) != 0 {
		t.Fatalf("unknown tag = filtered %d selected %+v", unknownTag.FilteredCount, unknownTag.SelectedTags)
	}
}

func TestPullsOrderingAndPagination(t *testing.T) {
	st := newFakeStore()
	repo := model.Repository{FullName: "acme/widget", Name: "widget", Owner: model.Owner{Login: "acme"}}
	author := model.User{Login: "alice"}
	mergedAt := testTime(3, 0)
	closedAt := testTime(4, 0)
	for i := 1; i <= 12; i++ {
		pr := model.PullRequest{Number: i, Title: fmt.Sprintf("PR %d", i), State: "open", Author: author, CreatedAt: testTime(1, 0), UpdatedAt: testTime(1, 0).Add(time.Duration(i) * time.Hour)}
		if i == 12 {
			pr.State = "merged"
			pr.MergedAt = &mergedAt
			pr.UpdatedAt = testTime(2, 0)
		}
		if i == 11 {
			pr.State = "closed"
			pr.ClosedAt = &closedAt
			pr.UpdatedAt = testTime(2, 0)
		}
		repo.PullRequests = append(repo.PullRequests, pr)
	}
	seedViewRepos(t, st, repo)
	tr := newTestTracker(st, newFakeGitHub())

	result, err := tr.Pulls(context.Background(), PullsQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if result.AllPullCount != 12 || result.OpenCount != 10 || result.ClosedCount != 2 {
		t.Fatalf("counts = %+v", result)
	}
	if len(result.Open) != 10 || result.OpenPageCount != 1 || result.Open[0].PR.Number != 10 {
		t.Fatalf("open page = len %d first %d", len(result.Open), result.Open[0].PR.Number)
	}
	if len(result.Closed) != 2 || result.Closed[0].PR.Number != 11 || result.Closed[1].PR.Number != 12 {
		t.Fatalf("closed order = %+v", result.Closed)
	}
}
