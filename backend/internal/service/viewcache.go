package service

import (
	"context"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"gitsion/backend/internal/model"
	"gitsion/backend/internal/store"
)

// viewLoadTimeout bounds one cache fill, which outlives the request that
// started it so the requests waiting on it are not cancelled along with it.
const viewLoadTimeout = 30 * time.Second

// viewData is one immutable read of the store: the public repositories and the
// feed built from them. Every reader shares it, so nothing may modify it.
type viewData struct {
	repos []model.Repository

	feedOnce sync.Once
	feed     []FeedActivity
}

// activities returns the feed of every public repository, newest first. It is
// built on first use, since only the dashboard needs it.
func (d *viewData) activities() []FeedActivity {
	d.feedOnce.Do(func() { d.feed = buildFeedActivities(d.repos) })
	return d.feed
}

// activitiesFor returns the feed of a subset of the cached repositories. The
// feed order is total, so filtering it equals building the subset's own feed.
func (d *viewData) activitiesFor(repos []model.Repository) []FeedActivity {
	all := d.activities()
	if len(repos) == len(d.repos) {
		return all
	}
	keep := make(map[string]struct{}, len(repos))
	for i := range repos {
		keep[repos[i].FullName] = struct{}{}
	}
	out := make([]FeedActivity, 0)
	for _, activity := range all {
		if _, ok := keep[activity.Repo.FullName]; ok {
			out = append(out, activity)
		}
	}
	return out
}

// viewCache keeps the last viewData until a repository is written. The store
// only changes through this process (tracking, untracking and syncing), so the
// cache needs no expiry; a second backend writing to the same database would.
type viewCache struct {
	mu    sync.Mutex
	gen   uint64
	data  *viewData
	group singleflight.Group
}

// invalidate drops the cached data. A fill that read the store before this
// call sees a newer generation and does not cache its result.
func (c *viewCache) invalidate() {
	c.mu.Lock()
	c.gen++
	c.data = nil
	c.mu.Unlock()
}

func (c *viewCache) get(ctx context.Context, load func(context.Context) (*viewData, error)) (*viewData, error) {
	c.mu.Lock()
	if data := c.data; data != nil {
		c.mu.Unlock()
		return data, nil
	}
	gen := c.gen
	c.mu.Unlock()

	// Concurrent misses share one read of the store. The generation is part of
	// the key so a request that starts after a write never joins an older read.
	value, err, _ := c.group.Do(strconv.FormatUint(gen, 10), func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), viewLoadTimeout)
		defer cancel()
		data, err := load(loadCtx)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.gen == gen {
			c.data = data
		}
		c.mu.Unlock()
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*viewData), nil
}

// views returns the cached public repositories, reading the store on a miss.
func (t *Tracker) views(ctx context.Context) (*viewData, error) {
	return t.viewCache.get(ctx, func(ctx context.Context) (*viewData, error) {
		repos, err := t.store.List(ctx, "")
		if err != nil {
			return nil, err
		}
		public := make([]model.Repository, 0, len(repos))
		for i := range repos {
			if !isPublicRepository(repos[i]) {
				continue
			}
			normalize(&repos[i])
			public = append(public, repos[i])
		}
		return &viewData{repos: public}, nil
	})
}

// invalidatingStore drops the view cache after every write, whether or not it
// succeeded, so no write path can leave stale views behind.
type invalidatingStore struct {
	store.RepositoryStore
	invalidate func()
}

func (s *invalidatingStore) Create(ctx context.Context, repo *model.Repository) error {
	defer s.invalidate()
	return s.RepositoryStore.Create(ctx, repo)
}

func (s *invalidatingStore) ReplaceSnapshot(ctx context.Context, repo *model.Repository) error {
	defer s.invalidate()
	return s.RepositoryStore.ReplaceSnapshot(ctx, repo)
}

func (s *invalidatingStore) Rename(ctx context.Context, owner, name string, repo *model.Repository) error {
	defer s.invalidate()
	return s.RepositoryStore.Rename(ctx, owner, name, repo)
}

func (s *invalidatingStore) Delete(ctx context.Context, owner, name string) (bool, error) {
	defer s.invalidate()
	return s.RepositoryStore.Delete(ctx, owner, name)
}
