package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"yaji/internal/issues"
)

// Both requests begin before the closure is enqueued, but the work lock
// serializes their writes after it. Transaction timestamps cannot order them.
func TestQueuedTopicRelinkDoesNotRestoreNotice(t *testing.T) {
	f := newResolutionFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	var requests sync.WaitGroup
	defer requests.Wait()
	defer cancel()
	store := f.env.store
	var topic string
	var original int64
	if err := store.QueryRow(ctx, `select topic_id,link_id from work_topic_issues where issue_id=$1`, f.issue).Scan(&topic, &original); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	queue := func(action string) error {
		body, err := json.Marshal(map[string]any{"action": action, "confirmed": true, "issueId": f.issue, "number": 1})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", f.owner.base+"/api/topics/"+topic+"/issues", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "queued-"+action)
		req.Header.Set("X-CSRF-Token", f.owner.csrf)
		requests.Go(func() {
			resp, err := f.owner.hc.Do(req)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					err = fmt.Errorf("%s: %s", action, resp.Status)
				}
			}
			results <- err
		})
		return nil
	}
	err := store.InTransaction(ctx, func(tx context.Context) error {
		var holder int
		if err := store.QueryRow(tx, `select pg_backend_pid() from works where id=$1 for update`, f.work).Scan(&holder); err != nil {
			return err
		}
		for index, action := range []string{"unlink", "link"} {
			if err := queue(action); err != nil {
				return err
			}
			// Include waiters blocked by the first queued request. Observe the chain
			// on a separate connection so that each poll gets fresh activity data.
			waitUntil(t, "queued "+action, 10*time.Second, func() bool {
				var n int
				err := store.QueryRow(ctx, `with recursive blocked(pid) as (
       select $1::int union
       select a.pid from pg_stat_activity a join blocked b on b.pid=any(pg_blocking_pids(a.pid))
       where a.datname=current_database() and a.wait_event_type='Lock'
     ) select count(*) from blocked where pid<>$1`, holder).Scan(&n)
				if err != nil {
					t.Fatal(err)
				}
				return n >= index+1
			})
		}
		_, err := issues.New(store).ResolveIssue(tx, issues.ResolveIssueInput{
			WorkID: f.work, IssueID: f.issue, ActorID: f.owner.userID, FixedVersionID: f.fix, Now: time.Now().UTC(),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := waitChan(t, results, "queued topic change", 10*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	var current, queued int64
	if err := store.QueryRow(ctx, `select l.link_id,o.topic_link_id from work_topic_issues l
   join notification_outbox o on o.issue_id=l.issue_id and o.type='topic_resolved'
   where l.issue_id=$1 and l.topic_id=$2 and o.user_id=$3`, f.issue, topic, f.starter.userID).Scan(&current, &queued); err != nil {
		t.Fatal(err)
	}
	if queued != original || current == original {
		t.Fatalf("original=%d queued=%d current=%d", original, queued, current)
	}
	// Both successful writes run the post-commit dispatcher. Check the inbox
	// regardless of which request delivered or suppressed the outbox row.
	discussionNotices(t, f.starter)
	discussionNotices(t, f.reporter, "issue_closed")
}
