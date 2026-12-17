package repo

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestStoreAgainstRealPostgres is opt-in and intentionally uses a real pgx
// Store against a database rebuilt from db/baseline/01-svc_user.sql. It never
// substitutes an in-memory repository. Only user_settings rows created below
// are deleted; the test does not assume it may wipe existing rows silently.
func TestStoreAgainstRealPostgres(t *testing.T) {
	dsn := os.Getenv("USER_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("USER_TEST_DATABASE_URL not set; run against an isolated pg database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	defer conn.Close(ctx)

	// The final baseline must have dropped every v1 identity object and old column.
	var usersRegclass *string
	if err := conn.QueryRow(ctx, "SELECT to_regclass('public.users')::text").Scan(&usersRegclass); err != nil {
		t.Fatalf("check users table: %v", err)
	}
	if usersRegclass != nil {
		t.Fatal("public.users still exists; apply the approved cleanup migration first")
	}
	var legacyCols int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name='user_settings' AND column_name='current_book_id'").Scan(&legacyCols); err != nil {
		t.Fatalf("check legacy column: %v", err)
	}
	if legacyCols != 0 {
		t.Fatal("user_settings.current_book_id still exists")
	}
	var tables []string
	rows, err := conn.Query(ctx, "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename")
	if err != nil {
		t.Fatalf("list public tables: %v", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate tables: %v", err)
	}
	if len(tables) != 1 || tables[0] != "user_settings" {
		t.Fatalf("public tables = %v, want only user_settings", tables)
	}
	var fkCount int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_constraint WHERE conrelid='public.user_settings'::regclass AND conname='user_settings_user_id_fkey'").Scan(&fkCount); err != nil {
		t.Fatalf("check old FK: %v", err)
	}
	if fkCount != 0 {
		t.Fatal("user_settings_user_id_fkey still exists")
	}

	// target baseline has zero rows after cleanup; tests create and remove their own.
	var initial int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM user_settings").Scan(&initial); err != nil {
		t.Fatalf("count initial rows: %v", err)
	}
	if initial != 0 {
		t.Fatalf("user_settings initially has %d rows, want 0-test-database after cleanup", initial)
	}
	var maxUser int64
	if err := conn.QueryRow(ctx, "SELECT COALESCE(MAX(user_id), 0) FROM user_settings").Scan(&maxUser); err != nil {
		t.Fatalf("read max user id: %v", err)
	}
	base := maxUser + 424242
	ids := []int64{base + 1, base + 2, base + 3}
	defer func() {
		// best effort cleanup of only the IDs reserved by this test
		_, _ = conn.Exec(context.Background(), "DELETE FROM user_settings WHERE user_id = ANY($1)", ids)
	}()

	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	// First read lazily creates one row with all defaults.
	got, err := store.Get(ctx, ids[0])
	if err != nil {
		t.Fatalf("first Get: %v", err)
	}
	if got.DailyRememberLimit != 20 || got.CurrentBookUID != nil || !got.AutoPopupDiscern || !got.HintEnabled || got.FSRSModelKind != "universal" {
		t.Fatalf("defaults = %+v", got)
	}
	if got.UpdatedAt.IsZero() {
		t.Fatal("default row has zero updated_at")
	}
	var count, rowID int64
	if err := conn.QueryRow(ctx, "SELECT count(*), min(id) FROM user_settings WHERE user_id=$1", ids[0]).Scan(&count, &rowID); err != nil {
		t.Fatalf("count after first Get: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows after first Get = %d, want 1", count)
	}
	again, err := store.Get(ctx, ids[0])
	if err != nil {
		t.Fatalf("second Get: %v", err)
	}
	var rowID2 int64
	if err := conn.QueryRow(ctx, "SELECT id FROM user_settings WHERE user_id=$1", ids[0]).Scan(&rowID2); err != nil {
		t.Fatalf("read row id: %v", err)
	}
	if rowID2 != rowID || !again.UpdatedAt.Equal(got.UpdatedAt) {
		t.Fatalf("second Get changed row: id %d -> %d, updated_at %v -> %v", rowID, rowID2, got.UpdatedAt, again.UpdatedAt)
	}

	// Concurrent first reads share one row and must not overwrite anything.
	const readers = 12
	var wg sync.WaitGroup
	readErrs := make(chan error, readers)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, e := store.Get(ctx, ids[1])
			if e != nil {
				readErrs <- e
				return
			}
			if s.DailyRememberLimit != 20 || s.FSRSModelKind != "universal" || s.CurrentBookUID != nil {
				readErrs <- errors.New("unexpected default from concurrent first read")
			}
		}()
	}
	wg.Wait()
	close(readErrs)
	for e := range readErrs {
		t.Fatalf("concurrent initial Get: %v", e)
	}
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM user_settings WHERE user_id=$1", ids[1]).Scan(&count); err != nil {
		t.Fatalf("count after concurrent Get: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows after concurrent Get = %d, want 1", count)
	}

	// Partial updates preserve untouched fields and explicit null clears the book.
	value := 25
	model := "personalized"
	if got, err = store.Update(ctx, ids[0], Patch{DailyRememberLimit: &value, FSRSModelKind: &model}); err != nil {
		t.Fatalf("partial Update: %v", err)
	}
	if got.DailyRememberLimit != 25 || got.FSRSModelKind != "personalized" || got.CurrentBookUID != nil || !got.HintEnabled || !got.AutoPopupDiscern {
		t.Fatalf("partial Update result = %+v", got)
	}
	book := "b_cet4"
	if got, err = store.Update(ctx, ids[0], Patch{CurrentBookUIDSet: true, CurrentBookUID: &book}); err != nil {
		t.Fatalf("set book: %v", err)
	}
	if got.CurrentBookUID == nil || *got.CurrentBookUID != "b_cet4" || got.DailyRememberLimit != 25 {
		t.Fatalf("set book result = %+v", got)
	}
	if got, err = store.Update(ctx, ids[0], Patch{CurrentBookUIDSet: true, CurrentBookUID: nil}); err != nil {
		t.Fatalf("clear book: %v", err)
	}
	if got.CurrentBookUID != nil {
		t.Fatalf("clear book result = %+v", got)
	}
	beforeEmpty := got
	if got, err = store.Update(ctx, ids[0], Patch{}); err != nil {
		t.Fatalf("empty Update: %v", err)
	}
	if !got.UpdatedAt.Equal(beforeEmpty.UpdatedAt) || got.DailyRememberLimit != beforeEmpty.DailyRememberLimit || got.FSRSModelKind != beforeEmpty.FSRSModelKind {
		t.Fatalf("empty Update changed row: before=%+v after=%+v", beforeEmpty, got)
	}

	// A failed statement must roll back the lazy insert too (atomic transaction).
	bad := "bogus"
	if _, err := store.Update(ctx, ids[2], Patch{FSRSModelKind: &bad}); err == nil {
		t.Fatal("invalid fsrs_model_kind Update succeeded, want DB check error")
	}
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM user_settings WHERE user_id=$1", ids[2]).Scan(&count); err != nil {
		t.Fatalf("count after failed Update: %v", err)
	}
	if count != 0 {
		t.Fatalf("failed Update left %d rows, want rollback to 0", count)
	}
	if got, err = store.Get(ctx, ids[2]); err != nil || got.DailyRememberLimit != 20 {
		t.Fatalf("Get after failed Update = %+v, %v", got, err)
	}
}
