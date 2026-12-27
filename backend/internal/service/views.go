package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"gitsion/backend/internal/model"
)

const (
	// feedPageSize mirrors the dashboard's initial activity window. The full
	// stream is only materialized and serialized when the caller asks for it.
	feedPageSize = 100
	// issuePageSize / pullPageSize mirror the first page of the collection pages.
	issuePageSize = 10
	pullPageSize  = 10
	// openedWindow keeps freshly created items labelled "opened", matching the
	// frontend's activity rules (GitHub updates updated_at shortly after create).
	openedWindow = 60 * time.Second
)

// FeedQuery selects the dashboard activity stream.
type FeedQuery struct {
	Owner  string
	Query  string
	Repo   string
	Period string
	Kinds  []string
	Labels []string
	Page   int
}

// ActivityOwner is the compact owner embedded in activity repositories.
type ActivityOwner struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatarUrl"`
}

// ActivityRepo is the compact repository embedded in an activity.
type ActivityRepo struct {
	FullName string        `json:"fullName"`
	Name     string        `json:"name"`
	Owner    ActivityOwner `json:"owner"`
}

// FeedActivity is the JSON shape the dashboard renders.
type FeedActivity struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Action    string       `json:"action"`
	Timestamp string       `json:"timestamp"`
	Actor     *model.User  `json:"actor,omitempty"`
	Title     string       `json:"title"`
	URL       string       `json:"url"`
	Repo      ActivityRepo `json:"repo"`
	Number    int          `json:"number,omitempty"`
	Branch    string       `json:"branch,omitempty"`
	Labels    []string     `json:"labels,omitempty"`
	Draft     bool         `json:"draft,omitempty"`
	Forced    bool         `json:"forced,omitempty"`
}

// FeedLabel is a label count shown in the dashboard filter row.
type FeedLabel struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// FeedKindCounts are the activity totals shown on the dashboard chips.
type FeedKindCounts struct {
	Push  int `json:"push"`
	Pull  int `json:"pull"`
	Issue int `json:"issue"`
}

// FeedResult is the complete payload for the dashboard, computed once on the
// backend instead of on every Cloudflare Worker request.
type FeedResult struct {
	Activities         []FeedActivity       `json:"activities"`
	FilteredCount      int                  `json:"filteredCount"`
	AllActivityCount   int                  `json:"allActivityCount"`
	KindCounts         FeedKindCounts       `json:"kindCounts"`
	Labels             []FeedLabel          `json:"labels"`
	Owners             []model.OwnerSummary `json:"owners"`
	TotalRepos         int                  `json:"totalRepos"`
	OwnerRepos         int                  `json:"ownerRepos"`
	MatchedRepos       int                  `json:"matchedRepos"`
	OpenIssues         int                  `json:"openIssues"`
	ReposWithOpenPR    int                  `json:"reposWithOpenPR"`
	LastSync           string               `json:"lastSync"`
	SelectedKinds      []string             `json:"selectedKinds"`
	SelectedLabels     []string             `json:"selectedLabels"`
	Ranking            []RepositoryRanking  `json:"ranking"`
	SelectedRepository string               `json:"selectedRepository"`
	SearchedRepos      int                  `json:"searchedRepos"`
	Page               int                  `json:"page"`
	PageCount          int                  `json:"pageCount"`
	Latest             string               `json:"latest"`
}

// RepositoryRanking is one repository's count of matching activities.
type RepositoryRanking struct {
	FullName string `json:"fullName"`
	Count    int    `json:"count"`
}

// Feed builds the dashboard feed, filters and aggregates on the server.
func (t *Tracker) Feed(ctx context.Context, q FeedQuery) (*FeedResult, error) {
	data, err := t.views(ctx)
	if err != nil {
		return nil, err
	}
	allRepos := data.repos

	ownerKey := strings.ToLower(strings.TrimSpace(q.Owner))
	terms := searchTerms(q.Query)
	ownerRepos := 0
	matched := make([]model.Repository, 0, len(allRepos))
	for _, repo := range allRepos {
		if ownerKey != "" && strings.ToLower(repo.Owner.Login) != ownerKey {
			continue
		}
		ownerRepos++
		if len(terms) > 0 && !repoMatches(repo, terms) {
			continue
		}
		matched = append(matched, repo)
	}

	repoFilter := strings.TrimSpace(q.Repo)
	repoKey := strings.ToLower(repoFilter)
	searched := filterRepositoriesByRepo(matched, repoKey)
	activeRepository := repoFilter
	if repoKey != "" {
		for _, repo := range matched {
			if strings.ToLower(repo.FullName) == repoKey {
				activeRepository = repo.FullName
				break
			}
		}
	}

	availableLabels := make(map[string]struct{})
	for _, repo := range matched {
		for _, issue := range repo.Issues {
			if issue.State == "closed" {
				continue
			}
			for _, label := range issue.Labels {
				availableLabels[label] = struct{}{}
			}
		}
	}
	labels := make([]string, 0, len(availableLabels))
	for label := range availableLabels {
		labels = append(labels, label)
	}
	sort.Slice(labels, func(i, j int) bool {
		li, lj := strings.ToLower(labels[i]), strings.ToLower(labels[j])
		if li != lj {
			return li < lj
		}
		return labels[i] < labels[j]
	})

	selectedKinds := validKinds(q.Kinds)
	kindSet := make(map[string]struct{}, len(selectedKinds))
	for _, kind := range selectedKinds {
		kindSet[kind] = struct{}{}
	}
	labelSet := make(map[string]struct{}, len(labels))
	for _, label := range labels {
		labelSet[label] = struct{}{}
	}
	selectedLabels := make([]string, 0, len(q.Labels))
	selectedLabelSet := make(map[string]struct{}, len(q.Labels))
	for _, label := range q.Labels {
		if _, ok := labelSet[label]; !ok {
			continue
		}
		if _, dup := selectedLabelSet[label]; dup {
			continue
		}
		selectedLabelSet[label] = struct{}{}
		selectedLabels = append(selectedLabels, label)
	}

	source := data.activitiesFor(matched)
	windowed := filterFeedPeriod(source, q.Period, time.Now().UTC())
	statsActivities := filterFeedRepo(windowed, repoKey)

	kindCounts := FeedKindCounts{}
	labelCounts := make(map[string]int)
	for _, activity := range statsActivities {
		switch activity.Kind {
		case "push":
			kindCounts.Push++
		case "pull":
			kindCounts.Pull++
		case "issue":
			kindCounts.Issue++
			seen := make(map[string]struct{}, len(activity.Labels))
			for _, label := range activity.Labels {
				if _, ok := seen[label]; ok {
					continue
				}
				seen[label] = struct{}{}
				labelCounts[label]++
			}
		}
	}
	labelRows := make([]FeedLabel, 0, len(labels))
	for _, label := range labels {
		labelRows = append(labelRows, FeedLabel{Label: label, Count: labelCounts[label]})
	}

	// The ranking compares repositories after period, kind and label filters,
	// before the single-repository filter narrows the visible feed.
	filteredAll := filterFeedKindsLabels(windowed, kindSet, selectedLabelSet)
	ranking := rankFeedActivities(filteredAll)
	filtered := filterFeedRepo(filteredAll, repoKey)

	filteredCount := len(filtered)
	pageCount := (filteredCount + feedPageSize - 1) / feedPageSize
	if pageCount < 1 {
		pageCount = 1
	}
	page := clampPage(q.Page, pageCount)
	latest := ""
	if filteredCount > 0 {
		latest = filtered[0].Timestamp
	}
	filtered = pageSlice(filtered, page, feedPageSize)

	openIssues := 0
	reposWithOpenPR := 0
	var lastSync time.Time
	for _, repo := range searched {
		for _, issue := range repo.Issues {
			if issue.State != "closed" {
				openIssues++
			}
		}
		if hasOpenPullRequest(repo) {
			reposWithOpenPR++
		}
		if validTime(repo.LastSyncedAt) && repo.LastSyncedAt.After(lastSync) {
			lastSync = repo.LastSyncedAt
		}
	}
	lastSyncText := ""
	if validTime(lastSync) {
		lastSyncText = lastSync.UTC().Format(time.RFC3339Nano)
	}

	return &FeedResult{
		Activities:         filtered,
		FilteredCount:      filteredCount,
		AllActivityCount:   len(statsActivities),
		KindCounts:         kindCounts,
		Labels:             labelRows,
		Owners:             ownersFromRepos(allRepos),
		TotalRepos:         len(allRepos),
		OwnerRepos:         ownerRepos,
		MatchedRepos:       len(matched),
		SearchedRepos:      len(searched),
		OpenIssues:         openIssues,
		ReposWithOpenPR:    reposWithOpenPR,
		LastSync:           lastSyncText,
		SelectedKinds:      selectedKinds,
		SelectedLabels:     selectedLabels,
		Ranking:            ranking,
		SelectedRepository: activeRepository,
		Page:               page,
		PageCount:          pageCount,
		Latest:             latest,
	}, nil
}

func filterRepositoriesByRepo(repos []model.Repository, repoKey string) []model.Repository {
	if repoKey == "" {
		return repos
	}
	out := make([]model.Repository, 0, 1)
	for _, repo := range repos {
		if strings.ToLower(repo.FullName) == repoKey {
			out = append(out, repo)
		}
	}
	return out
}

func filterFeedRepo(activities []FeedActivity, repoKey string) []FeedActivity {
	if repoKey == "" {
		return activities
	}
	out := make([]FeedActivity, 0)
	for _, activity := range activities {
		if strings.ToLower(activity.Repo.FullName) == repoKey {
			out = append(out, activity)
		}
	}
	return out
}

func filterFeedPeriod(activities []FeedActivity, period string, now time.Time) []FeedActivity {
	if period == "all" {
		return activities
	}
	days := 7
	if period == "30d" {
		days = 30
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	out := make([]FeedActivity, 0, len(activities))
	for _, activity := range activities {
		at, err := time.Parse(time.RFC3339Nano, activity.Timestamp)
		if err != nil {
			continue
		}
		if !at.Before(cutoff) && !at.After(now) {
			out = append(out, activity)
		}
	}
	return out
}

func filterFeedKindsLabels(
	activities []FeedActivity,
	kindSet map[string]struct{},
	selectedLabelSet map[string]struct{},
) []FeedActivity {
	filtered := make([]FeedActivity, 0, len(activities))
	for _, activity := range activities {
		if len(kindSet) > 0 {
			if _, ok := kindSet[activity.Kind]; !ok {
				continue
			}
		}
		if len(selectedLabelSet) > 0 {
			if activity.Kind != "issue" {
				continue
			}
			matchedLabel := false
			for _, label := range activity.Labels {
				if _, ok := selectedLabelSet[label]; ok {
					matchedLabel = true
					break
				}
			}
			if !matchedLabel {
				continue
			}
		}
		filtered = append(filtered, activity)
	}
	return filtered
}

func rankFeedActivities(activities []FeedActivity) []RepositoryRanking {
	counts := make(map[string]int)
	for _, activity := range activities {
		counts[activity.Repo.FullName]++
	}
	ranking := make([]RepositoryRanking, 0, len(counts))
	for fullName, count := range counts {
		ranking = append(ranking, RepositoryRanking{FullName: fullName, Count: count})
	}
	sort.Slice(ranking, func(i, j int) bool {
		if ranking[i].Count != ranking[j].Count {
			return ranking[i].Count > ranking[j].Count
		}
		return compareStrings(ranking[i].FullName, ranking[j].FullName) < 0
	})
	return ranking
}

// EntryRepo is the compact repository embedded in issue and pull request lists.
type EntryRepo struct {
	FullName string      `json:"fullName"`
	Name     string      `json:"name"`
	Owner    model.Owner `json:"owner"`
}

// IssueEntry pairs an issue with its repository.
type IssueEntry struct {
	Issue model.Issue `json:"issue"`
	Repo  EntryRepo   `json:"repo"`
}

// PullRequestEntry pairs a pull request with its repository.
type PullRequestEntry struct {
	PR   model.PullRequest `json:"pr"`
	Repo EntryRepo         `json:"repo"`
}

// TagCount is an issue tag and how many issues carry it.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// IssueStateCounts is the open/closed split for issues.
type IssueStateCounts struct {
	Open   int `json:"open"`
	Closed int `json:"closed"`
}

// IssuesQuery selects the issue page view.
type IssuesQuery struct {
	Tags       []string
	States     []string
	OpenPage   int
	ClosedPage int
}

// IssuesResult is the complete payload for the /issues page.
type IssuesResult struct {
	Open             []IssueEntry     `json:"open"`
	Closed           []IssueEntry     `json:"closed"`
	OpenCount        int              `json:"openCount"`
	ClosedCount      int              `json:"closedCount"`
	OpenPage         int              `json:"openPage"`
	ClosedPage       int              `json:"closedPage"`
	OpenPageCount    int              `json:"openPageCount"`
	ClosedPageCount  int              `json:"closedPageCount"`
	AllStateCounts   IssueStateCounts `json:"allStateCounts"`
	StateCounts      IssueStateCounts `json:"stateCounts"`
	TagCounts        []TagCount       `json:"tagCounts"`
	AllIssueCount    int              `json:"allIssueCount"`
	FilteredCount    int              `json:"filteredCount"`
	StateScopedCount int              `json:"stateScopedCount"`
	SelectedTags     []string         `json:"selectedTags"`
	SelectedStates   []string         `json:"selectedStates"`
	TotalRepos       int              `json:"totalRepos"`
}

// Issues builds all filters and the first page of issues on the server.
func (t *Tracker) Issues(ctx context.Context, q IssuesQuery) (*IssuesResult, error) {
	data, err := t.views(ctx)
	if err != nil {
		return nil, err
	}
	repos := data.repos
	all := collectIssues(repos)
	allStateCounts := countIssueStates(all)
	allTags := countIssueTags(all)

	available := make(map[string]struct{}, len(allTags))
	for _, row := range allTags {
		available[row.Tag] = struct{}{}
	}
	selectedTags := make([]string, 0, len(q.Tags))
	tagSet := make(map[string]struct{}, len(q.Tags))
	for _, tag := range q.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if _, ok := available[tag]; !ok {
			continue
		}
		if _, dup := tagSet[tag]; dup {
			continue
		}
		tagSet[tag] = struct{}{}
		selectedTags = append(selectedTags, tag)
	}
	selectedStates := make([]string, 0, 2)
	stateSet := make(map[string]struct{}, 2)
	for _, state := range q.States {
		if state != "open" && state != "closed" {
			continue
		}
		if _, dup := stateSet[state]; dup {
			continue
		}
		stateSet[state] = struct{}{}
		selectedStates = append(selectedStates, state)
	}

	tagFiltered := all
	if len(tagSet) > 0 {
		tagFiltered = make([]IssueEntry, 0, len(all))
		for _, entry := range all {
			labels := make(map[string]struct{}, len(entry.Issue.Labels))
			for _, label := range entry.Issue.Labels {
				labels[label] = struct{}{}
			}
			ok := true
			for tag := range tagSet {
				if _, found := labels[tag]; !found {
					ok = false
					break
				}
			}
			if ok {
				tagFiltered = append(tagFiltered, entry)
			}
		}
	}
	stateCounts := countIssueStates(tagFiltered)
	filtered := filterIssueStates(tagFiltered, stateSet)
	stateScoped := filterIssueStates(all, stateSet)

	var tagCounts []TagCount
	if len(tagSet) > 0 || len(stateSet) > 0 {
		tagCounts = countIssueTags(filtered)
		present := make(map[string]struct{}, len(tagCounts))
		for _, row := range tagCounts {
			present[row.Tag] = struct{}{}
		}
		for _, tag := range selectedTags {
			if _, ok := present[tag]; !ok {
				tagCounts = append(tagCounts, TagCount{Tag: tag, Count: 0})
			}
		}
		sortTagCounts(tagCounts)
	} else {
		tagCounts = allTags
	}

	open := make([]IssueEntry, 0)
	closed := make([]IssueEntry, 0)
	for _, entry := range filtered {
		if entry.Issue.State == "closed" {
			closed = append(closed, entry)
		} else {
			open = append(open, entry)
		}
	}
	sortIssues(open, false)
	sortIssues(closed, true)

	openCount, closedCount := len(open), len(closed)
	openPageCount := (openCount + issuePageSize - 1) / issuePageSize
	if openPageCount < 1 {
		openPageCount = 1
	}
	closedPageCount := (closedCount + issuePageSize - 1) / issuePageSize
	if closedPageCount < 1 {
		closedPageCount = 1
	}
	openPage := clampPage(q.OpenPage, openPageCount)
	closedPage := clampPage(q.ClosedPage, closedPageCount)
	open = pageSlice(open, openPage, issuePageSize)
	closed = pageSlice(closed, closedPage, issuePageSize)

	return &IssuesResult{
		Open:             open,
		Closed:           closed,
		OpenCount:        openCount,
		ClosedCount:      closedCount,
		OpenPage:         openPage,
		ClosedPage:       closedPage,
		OpenPageCount:    openPageCount,
		ClosedPageCount:  closedPageCount,
		AllStateCounts:   allStateCounts,
		StateCounts:      stateCounts,
		TagCounts:        tagCounts,
		AllIssueCount:    len(all),
		FilteredCount:    len(filtered),
		StateScopedCount: len(stateScoped),
		SelectedTags:     selectedTags,
		SelectedStates:   selectedStates,
		TotalRepos:       len(repos),
	}, nil
}

// PullsQuery selects the pull request page view.
type PullsQuery struct {
	OpenPage   int
	ClosedPage int
}

// PullsResult is the complete payload for the /pulls page.
type PullsResult struct {
	Open            []PullRequestEntry `json:"open"`
	Closed          []PullRequestEntry `json:"closed"`
	OpenCount       int                `json:"openCount"`
	ClosedCount     int                `json:"closedCount"`
	OpenPage        int                `json:"openPage"`
	ClosedPage      int                `json:"closedPage"`
	OpenPageCount   int                `json:"openPageCount"`
	ClosedPageCount int                `json:"closedPageCount"`
	AllPullCount    int                `json:"allPullCount"`
	TotalRepos      int                `json:"totalRepos"`
}

// Pulls builds the pull request page payload on the server.
func (t *Tracker) Pulls(ctx context.Context, q PullsQuery) (*PullsResult, error) {
	data, err := t.views(ctx)
	if err != nil {
		return nil, err
	}
	repos := data.repos
	all := collectPullRequests(repos)
	open := make([]PullRequestEntry, 0)
	closed := make([]PullRequestEntry, 0)
	for _, entry := range all {
		if entry.PR.State == "open" {
			open = append(open, entry)
		} else {
			closed = append(closed, entry)
		}
	}
	sortPullRequests(open, false)
	sortPullRequests(closed, true)

	openCount, closedCount := len(open), len(closed)
	openPageCount := (openCount + pullPageSize - 1) / pullPageSize
	if openPageCount < 1 {
		openPageCount = 1
	}
	closedPageCount := (closedCount + pullPageSize - 1) / pullPageSize
	if closedPageCount < 1 {
		closedPageCount = 1
	}
	openPage := clampPage(q.OpenPage, openPageCount)
	closedPage := clampPage(q.ClosedPage, closedPageCount)
	open = pageSlice(open, openPage, pullPageSize)
	closed = pageSlice(closed, closedPage, pullPageSize)
	return &PullsResult{
		Open:            open,
		Closed:          closed,
		OpenCount:       openCount,
		ClosedCount:     closedCount,
		OpenPage:        openPage,
		ClosedPage:      closedPage,
		OpenPageCount:   openPageCount,
		ClosedPageCount: closedPageCount,
		AllPullCount:    len(all),
		TotalRepos:      len(repos),
	}, nil
}

func searchTerms(query string) []string {
	return strings.Fields(strings.ToLower(strings.TrimSpace(query)))
}

func repoMatches(repo model.Repository, terms []string) bool {
	parts := make([]string, 0, 4+len(repo.Contributors))
	parts = append(parts, repo.Name, repo.FullName, repo.Owner.Login)
	for _, contributor := range repo.Contributors {
		parts = append(parts, contributor.Login)
	}
	haystack := strings.ToLower(strings.Join(parts, " "))
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

func validKinds(input []string) []string {
	seen := make(map[string]struct{}, 3)
	out := make([]string, 0, 3)
	for _, kind := range input {
		if kind != "push" && kind != "pull" && kind != "issue" {
			continue
		}
		if _, dup := seen[kind]; dup {
			continue
		}
		seen[kind] = struct{}{}
		out = append(out, kind)
	}
	return out
}

func validTime(t time.Time) bool {
	return !t.IsZero() && t.Year() >= 1970
}

func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func activityRepo(repo model.Repository) ActivityRepo {
	return ActivityRepo{
		FullName: repo.FullName,
		Name:     repo.Name,
		Owner: ActivityOwner{
			Login:     repo.Owner.Login,
			AvatarURL: repo.Owner.AvatarURL,
		},
	}
}

func zeroSHA(value string) bool {
	return value == "" || strings.Trim(value, "0") == ""
}

func buildFeedActivities(repos []model.Repository) []FeedActivity {
	activities := make([]FeedActivity, 0)
	for i := range repos {
		repo := &repos[i]
		repoRef := activityRepo(*repo)
		for _, push := range repo.Pushes {
			if !validTime(push.Timestamp) || push.Actor.Login == "" || push.ID <= 0 ||
				push.Ref == "" || zeroSHA(push.After) {
				continue
			}
			branch := strings.TrimPrefix(push.Ref, "refs/heads/")
			url := repo.HTMLURL + "/commit/" + push.After
			if !zeroSHA(push.Before) {
				url = repo.HTMLURL + "/compare/" + push.Before + "..." + push.After
			}
			actor := push.Actor
			activities = append(activities, FeedActivity{
				ID:        "push:" + repo.FullName + ":" + itoa64(push.ID),
				Kind:      "push",
				Action:    "pushed",
				Timestamp: formatTime(push.Timestamp),
				Actor:     &actor,
				Title:     branch,
				URL:       url,
				Repo:      repoRef,
				Branch:    branch,
				Forced:    push.Forced,
			})
		}
		for _, pr := range repositoryPullRequests(*repo) {
			activity, ok := pullActivity(*repo, repoRef, pr)
			if ok {
				activities = append(activities, activity)
			}
		}
		for _, issue := range repo.Issues {
			if issue.State == "closed" {
				continue
			}
			activity, ok := issueActivity(*repo, repoRef, issue)
			if ok {
				activities = append(activities, activity)
			}
		}
	}
	sort.SliceStable(activities, func(i, j int) bool {
		if activities[i].Timestamp != activities[j].Timestamp {
			return activities[i].Timestamp > activities[j].Timestamp
		}
		return activities[i].ID < activities[j].ID
	})
	return activities
}

func pullActivity(repo model.Repository, repoRef ActivityRepo, pr model.PullRequest) (FeedActivity, bool) {
	updated, created := pr.UpdatedAt, pr.CreatedAt
	var merged, closed time.Time
	if pr.MergedAt != nil {
		merged = *pr.MergedAt
	}
	if pr.ClosedAt != nil {
		closed = *pr.ClosedAt
	}
	var at time.Time
	switch {
	case pr.State == "merged":
		switch {
		case validTime(merged):
			at = merged
		case validTime(closed):
			at = closed
		default:
			at = firstValid(updated, created)
		}
	case pr.State == "closed":
		switch {
		case validTime(closed):
			at = closed
		default:
			at = firstValid(updated, created)
		}
	default:
		at = firstValid(updated, created)
	}
	if !validTime(at) {
		return FeedActivity{}, false
	}

	action := "updated"
	switch {
	case pr.State == "merged":
		action = "merged"
	case pr.State == "closed":
		action = "closed"
	case validTime(created) && !at.Before(created) && at.Sub(created) <= openedWindow:
		action = "opened"
		at = created
	}

	var actor *model.User
	switch {
	case action == "merged" && pr.MergedBy != nil && pr.MergedBy.Login != "":
		mergedBy := *pr.MergedBy
		actor = &mergedBy
	case action == "opened":
		author := pr.Author
		actor = &author
	}
	_ = repo
	return FeedActivity{
		ID:        "pull:" + repo.FullName + "#" + itoa(pr.Number),
		Kind:      "pull",
		Action:    action,
		Timestamp: formatTime(at),
		Actor:     actor,
		Title:     pr.Title,
		URL:       pr.HTMLURL,
		Repo:      repoRef,
		Number:    pr.Number,
		Draft:     pr.Draft,
	}, true
}

func issueActivity(repo model.Repository, repoRef ActivityRepo, issue model.Issue) (FeedActivity, bool) {
	updated, created := issue.UpdatedAt, issue.CreatedAt
	at := firstValid(updated, created)
	if !validTime(at) {
		return FeedActivity{}, false
	}
	action := "updated"
	if validTime(created) && !at.Before(created) && at.Sub(created) <= openedWindow {
		action = "opened"
		at = created
	}
	var actor *model.User
	if action == "opened" {
		author := issue.Author
		actor = &author
	}
	var labels []string
	if len(issue.Labels) > 0 {
		labels = append(labels, issue.Labels...)
	}
	return FeedActivity{
		ID:        "issue:" + repo.FullName + "#" + itoa(issue.Number),
		Kind:      "issue",
		Action:    action,
		Timestamp: formatTime(at),
		Actor:     actor,
		Title:     issue.Title,
		URL:       issue.HTMLURL,
		Repo:      repoRef,
		Number:    issue.Number,
		Labels:    labels,
	}, true
}

func firstValid(values ...time.Time) time.Time {
	for _, value := range values {
		if validTime(value) {
			return value
		}
	}
	return time.Time{}
}

func repositoryPullRequests(repo model.Repository) []model.PullRequest {
	if len(repo.PullRequests) > 0 {
		return repo.PullRequests
	}
	if repo.LatestPR != nil {
		return []model.PullRequest{*repo.LatestPR}
	}
	return nil
}

func hasOpenPullRequest(repo model.Repository) bool {
	for _, pr := range repositoryPullRequests(repo) {
		if pr.State == "open" && !pr.Draft {
			return true
		}
	}
	return false
}

func entryRepo(repo model.Repository) EntryRepo {
	return EntryRepo{FullName: repo.FullName, Name: repo.Name, Owner: repo.Owner}
}

func collectIssues(repos []model.Repository) []IssueEntry {
	total := 0
	for _, repo := range repos {
		total += len(repo.Issues)
	}
	out := make([]IssueEntry, 0, total)
	for _, repo := range repos {
		ref := entryRepo(repo)
		for _, issue := range repo.Issues {
			out = append(out, IssueEntry{Issue: issue, Repo: ref})
		}
	}
	return out
}

func collectPullRequests(repos []model.Repository) []PullRequestEntry {
	out := make([]PullRequestEntry, 0)
	for _, repo := range repos {
		ref := entryRepo(repo)
		for _, pr := range repositoryPullRequests(repo) {
			out = append(out, PullRequestEntry{PR: pr, Repo: ref})
		}
	}
	return out
}

func countIssueStates(entries []IssueEntry) IssueStateCounts {
	var counts IssueStateCounts
	for _, entry := range entries {
		if entry.Issue.State == "closed" {
			counts.Closed++
		} else {
			counts.Open++
		}
	}
	return counts
}

func filterIssueStates(entries []IssueEntry, states map[string]struct{}) []IssueEntry {
	if len(states) == 0 || len(states) >= 2 {
		return entries
	}
	_, wantOpen := states["open"]
	out := make([]IssueEntry, 0, len(entries))
	for _, entry := range entries {
		isOpen := entry.Issue.State != "closed"
		if isOpen == wantOpen {
			out = append(out, entry)
		}
	}
	return out
}

func countIssueTags(entries []IssueEntry) []TagCount {
	counts := make(map[string]int)
	for _, entry := range entries {
		seen := make(map[string]struct{}, len(entry.Issue.Labels))
		for _, label := range entry.Issue.Labels {
			if _, ok := seen[label]; ok {
				continue
			}
			seen[label] = struct{}{}
			counts[label]++
		}
	}
	rows := make([]TagCount, 0, len(counts))
	for tag, count := range counts {
		rows = append(rows, TagCount{Tag: tag, Count: count})
	}
	sortTagCounts(rows)
	return rows
}

func sortTagCounts(rows []TagCount) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		li, lj := strings.ToLower(rows[i].Tag), strings.ToLower(rows[j].Tag)
		if li != lj {
			return li < lj
		}
		return rows[i].Tag < rows[j].Tag
	})
}

func issueTime(issue model.Issue, closed bool) time.Time {
	if closed {
		if issue.ClosedAt != nil && validTime(*issue.ClosedAt) {
			return *issue.ClosedAt
		}
	}
	return firstValid(issue.UpdatedAt, issue.CreatedAt)
}

func sortIssues(entries []IssueEntry, closed bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		ti, tj := issueTime(entries[i].Issue, closed), issueTime(entries[j].Issue, closed)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		if c := compareStrings(entries[i].Repo.FullName, entries[j].Repo.FullName); c != 0 {
			return c < 0
		}
		return entries[i].Issue.Number < entries[j].Issue.Number
	})
}

func pullRequestTime(pr model.PullRequest, closed bool) time.Time {
	if closed {
		if pr.ClosedAt != nil && validTime(*pr.ClosedAt) {
			return *pr.ClosedAt
		}
		if pr.MergedAt != nil && validTime(*pr.MergedAt) {
			return *pr.MergedAt
		}
	}
	return firstValid(pr.UpdatedAt, pr.CreatedAt)
}

func sortPullRequests(entries []PullRequestEntry, closed bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		ti, tj := pullRequestTime(entries[i].PR, closed), pullRequestTime(entries[j].PR, closed)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		if c := compareStrings(entries[i].Repo.FullName, entries[j].Repo.FullName); c != 0 {
			return c < 0
		}
		return entries[i].PR.Number < entries[j].PR.Number
	})
}

func compareStrings(a, b string) int {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	if la < lb {
		return -1
	}
	if la > lb {
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func clampPage(page, pageCount int) int {
	if page < 1 {
		return 1
	}
	if page > pageCount {
		return pageCount
	}
	return page
}

func pageSlice[T any](items []T, page, size int) []T {
	start := (page - 1) * size
	if start >= len(items) {
		return items[:0]
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}

// SitemapRepo is the compact repository record the sitemap needs.
type SitemapRepo struct {
	Owner           string `json:"owner"`
	Name            string `json:"name"`
	PushedAt        string `json:"pushedAt"`
	IssuesUpdatedAt string `json:"issuesUpdatedAt"`
	PullsUpdatedAt  string `json:"pullsUpdatedAt"`
}

// Sitemap returns repository metadata without the activity arrays, so the
// sitemap does not have to transfer and parse every cached snapshot.
func (t *Tracker) Sitemap(ctx context.Context) ([]SitemapRepo, error) {
	data, err := t.views(ctx)
	if err != nil {
		return nil, err
	}
	repos := data.repos
	entries := make([]SitemapRepo, 0, len(repos))
	for _, repo := range repos {
		var issuesUpdated, pullsUpdated time.Time
		for _, issue := range repo.Issues {
			if validTime(issue.UpdatedAt) && issue.UpdatedAt.After(issuesUpdated) {
				issuesUpdated = issue.UpdatedAt
			}
		}
		for _, pr := range repositoryPullRequests(repo) {
			if validTime(pr.UpdatedAt) && pr.UpdatedAt.After(pullsUpdated) {
				pullsUpdated = pr.UpdatedAt
			}
		}
		entries = append(entries, SitemapRepo{
			Owner:           repo.Owner.Login,
			Name:            repo.Name,
			PushedAt:        optionalTime(repo.PushedAt),
			IssuesUpdatedAt: optionalTime(issuesUpdated),
			PullsUpdatedAt:  optionalTime(pullsUpdated),
		})
	}
	return entries, nil
}

func optionalTime(t time.Time) string {
	if !validTime(t) {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
