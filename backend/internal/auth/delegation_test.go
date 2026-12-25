package auth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

// Use the real 0041 CHECK constraint. Offset only the application timestamp,
// never the database server or host clock. Roll back the synthetic member.
func TestDelegationClockSkew(t *testing.T) {
	url := os.Getenv("YAJI_TEST_DATABASE_URL")
	if url == "" || os.Getenv("YAJI_DISABLE_INTEGRATION") == "1" {
		t.Skip("requires an isolated PostgreSQL instance")
	}
	ctx := t.Context()
	store, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	d := platform.Delegation{
		Binding: platform.Binding{Issuer: "https://issuer.example.test", SID: "00000000-0000-4000-8000-000000000002", Version: 7, Policy: 3},
		Target:  platform.Target{ClientID: platform.GatewayID, Resource: "https://rp.example.test/mcp", Purpose: "read", Scope: ScopeRead},
	}
	token := &DelegatedToken{MemberID: ids.New("usr")}
	if err = tx.QueryRow(ctx, `insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
        values($1,$2,'test',$3,gen_random_uuid(),'member',now(),now()) returning subject::text`,
		token.MemberID, "u"+ids.HexToken(10), d.Issuer).Scan(&d.Sub); err != nil {
		t.Fatal(err)
	}
	for _, skew := range []time.Duration{-1500 * time.Millisecond, 1500 * time.Millisecond} {
		for _, life := range []int64{80, 900} {
			var dbNow time.Time
			if err = tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&dbNow); err != nil {
				t.Fatal(err)
			}
			appNow := dbNow.Add(skew)
			end := dbNow.Unix() + life
			token.Access, d.AssertionJTI = ids.Token(32), ids.Token(24)
			deadline, err := insertDelegation(ctx, tx, token, d, dbNow.Unix()+60, end, appNow)
			if err != nil {
				t.Fatalf("skew %s: %v", skew, err)
			}
			var created, expires time.Time
			if err = tx.QueryRow(ctx, `select created_at,expires_at from delegation_tokens where token_hash=$1`, HashToken(token.Access)).Scan(&created, &expires); err != nil {
				t.Fatal(err)
			}
			ttl := deadline.Sub(appNow)
			if ttl <= 0 || ttl > 300*time.Second || ttl > expires.Sub(created) || deadline.After(expires) || expires.After(time.Unix(end, 0)) || expires.After(appNow.Add(300*time.Second)) {
				t.Fatalf("invalid deadline: skew=%s life=%d ttl=%s", skew, life, ttl)
			}
		}
	}
	var now time.Time
	if err = tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []time.Duration{-2 * time.Second, 2 * time.Second} {
		token.Access = ids.Token(32)
		if _, err = insertDelegation(ctx, tx, token, d, now.Unix(), now.Unix()+900, now.Add(offset)); !errors.Is(err, platform.Denied) {
			t.Fatalf("expired proof: %v", err)
		}
	}
}
