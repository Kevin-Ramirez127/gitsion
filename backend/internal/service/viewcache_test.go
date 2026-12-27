package service

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"gitsion/backend/internal/model"
)

// countingStore counts full reads of the store.
type countingStore struct {
	*fakeStore
	lists atomic.Int64
}

func (s *countingStore) List(ctx context.Context, owner string) ([]model.Repository, error) {
	s.lists.Add(1)
	return s.fakeStore.List(ctx, owner)
}

func newCountingTracker(gh *fakeGitHub) (*Tracker, *countingStore) {
	st := &countingStore{fakeStore: newFakeStore()}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewTracker(st, gh, logger, time.Hour, 2), st
}

func TestViewsReadTheStoreOnceUntilAWrite(t *testing.T) {
	ctx := context.Background()
	gh := newFakeGitHub()
	tr, st := newCountingTracker(gh)

	if _, err := tr.Track(ctx, "acme/widget"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		repos, err := tr.List(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(repos) != 1 {
			t.Fatalf("got %d repositories, want 1", len(repos))
		}
	}
	if _, err := tr.Feed(ctx, FeedQuery{Period: "all"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Issues(ctx, IssuesQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Pulls(ctx, PullsQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Sitemap(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Owners(ctx); err != nil {
		t.Fatal(err)
	}
	if got := st.lists.Load(); got != 1 {
		t.Fatalf("store was listed %d times, want 1", got)
	}

	if _, err := tr.Track(ctx, "acme/gadget"); err != nil {
		t.Fatal(err)
	}
	repos, err := tr.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 2 {
		t.Fatalf("after tracking got %d repositories, want 2", len(repos))
	}

	if _, err := tr.Untrack(ctx, "acme", "gadget"); err != nil {
		t.Fatal(err)
	}
	repos, err = tr.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 {
		t.Fatalf("after untracking got %d repositories, want 1", len(repos))
	}
}

func TestViewsSeeEverySync(t *testing.T) {
	ctx := context.Background()
	gh := newFakeGitHub()
	tr, _ := newCountingTracker(gh)

	if _, err := tr.Track(ctx, "acme/widget"); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.List(ctx, ""); err != nil {
		t.Fatal(err)
	}

	gh.mu.Lock()
	gh.snapshot.Stars = 99
	gh.mu.Unlock()
	if _, err := tr.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	repos, err := tr.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 || repos[0].Stars != 99 {
		t.Fatalf("list did not reflect the sync: %+v", repos)
	}
}

func TestFeedOfASubsetMatchesItsOwnFeed(t *testing.T) {
	ctx := context.Background()
	st := newFakeStore()
	actor := model.User{Login: "alice"}
	var acme []model.Repository
	for i, fullName := range []string{"acme/a", "other/b", "acme/c"} {
		owner, name, _ := ParseRepoRef(fullName)
		repo := model.Repository{
			FullName: fullName, Name: name, Owner: model.Owner{Login: owner},
			HTMLURL: "https://github.com/" + fullName, Visibility: "public",
		}
		for j := 0; j < 4; j++ {
			repo.Pushes = append(repo.Pushes, model.Push{
				ID: int64(i*10 + j + 1), Actor: actor, Ref: "refs/heads/main", After: "abc123",
				// Timestamps interleave across repositories and tie between them.
				Timestamp: testTime(1+j, i%2),
			})
		}
		seedViewRepos(t, st, repo)
		if owner == "acme" {
			normalize(&repo)
			acme = append(acme, repo)
		}
	}
	tr := newTestTracker(st, newFakeGitHub())

	result, err := tr.Feed(ctx, FeedQuery{Owner: "acme", Period: "all"})
	if err != nil {
		t.Fatal(err)
	}
	want := buildFeedActivities(acme)
	if len(want) != 8 {
		t.Fatalf("expected 8 activities to compare, got %d", len(want))
	}
	if !reflect.DeepEqual(result.Activities, want) {
		t.Fatalf("subset feed differs:\n got %+v\nwant %+v", result.Activities, want)
	}
}

func TestViewCacheDoesNotKeepAReadThatRacedAWrite(t *testing.T) {
	ctx := context.Background()
	var cache viewCache
	loads := 0
	stale := &viewData{}
	if _, err := cache.get(ctx, func(context.Context) (*viewData, error) {
		loads++
		cache.invalidate() // a write lands while the store is being read
		return stale, nil
	}); err != nil {
		t.Fatal(err)
	}
	fresh := &viewData{}
	for i := 0; i < 2; i++ {
		got, err := cache.get(ctx, func(context.Context) (*viewData, error) {
			loads++
			return fresh, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got != fresh {
			t.Fatal("cache served the read that raced the write")
		}
	}
	if loads != 2 {
		t.Fatalf("loaded %d times, want 2", loads)
	}
}
