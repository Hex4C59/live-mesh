//go:build dbtest

package main

import (
	"bytes"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/testdb"
)

// Invoke the product entry point in a separate process, without a prebuilt binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "room" {
		main()
		return
	}
	os.Exit(m.Run())
}

func checkRow(t *testing.T, dsn, title string, version int64) {
	t.Helper()
	c := testdb.Connect(t, dsn)
	var count, id int
	var got, host string
	var v int64
	err := c.QueryRow(t.Context(), "SELECT count(*) OVER(), room_id, title, owner_id, profile_version FROM room_profiles").Scan(&count, &id, &got, &host, &v)
	if err != nil || count != 1 || id != 1001 || host != "A" || got != title || v != version {
		t.Fatalf("unexpected row: n=%d room=%d owner=%q title=%q version=%d", count, id, host, got, v)
	}
}

func TestProfileInitAC04(t *testing.T) {
	dsn := testdb.New(t)
	initProfile(t, os.Args[0], dsn)
	checkRow(t, dsn, "晚间直播", 1)
}

func profileCommand(t *testing.T, dsn string, success bool, want string, args ...string) {
	t.Helper()
	out, err := maintenance(t, os.Args[0], dsn, args...).CombinedOutput()
	expectResult(t, out, err, success, want)
}

func seededProfile(t *testing.T) string {
	t.Helper()
	dsn := testdb.New(t)
	initProfile(t, os.Args[0], dsn)
	return dsn
}

func TestProfileShowAC06(t *testing.T) {
	dsn := seededProfile(t)
	for range 2 {
		profileCommand(t, dsn, true, `room=1001 title="晚间直播" owner=A version=1`, "show")
	}
	checkRow(t, dsn, "晚间直播", 1)
}

func execTestSQL(t *testing.T, dsn, query string) {
	t.Helper()
	if _, err := testdb.Connect(t, dsn).Exec(t.Context(), query); err != nil {
		t.Fatalf("fixture failed: %T", err)
	}
}
func TestProfilePreserveAC05(t *testing.T) {
	dsn := seededProfile(t)
	execTestSQL(t, dsn, "UPDATE room_profiles SET title='周末直播',profile_version=2")
	profileCommand(t, dsn, true, "EXISTS", "init")
	checkRow(t, dsn, "周末直播", 2)
}

func TestProfileMissingAC12(t *testing.T) {
	dsn := testdb.New(t)
	profileCommand(t, dsn, false, "PROFILE_NOT_INITIALIZED", "show")
	initProfile(t, os.Args[0], dsn)
	execTestSQL(t, dsn, "DELETE FROM room_profiles")
	profileCommand(t, dsn, false, "ROOM_NOT_FOUND", "show")
	initProfile(t, os.Args[0], dsn)
	checkRow(t, dsn, "晚间直播", 1)
}

func TestProfileCorruptAC13(t *testing.T) {
	for _, change := range []string{"title='  '", "owner_id=''", "owner_id='B'", "profile_version=0"} {
		t.Run(change, func(t *testing.T) {
			dsn := seededProfile(t)
			if change == "profile_version=0" {
				execTestSQL(t, dsn, "ALTER TABLE room_profiles DROP CONSTRAINT room_profiles_profile_version_check")
			}
			execTestSQL(t, dsn, "UPDATE room_profiles SET "+change)
			for _, action := range []string{"show", "init"} {
				profileCommand(t, dsn, false, "INVALID_PROFILE", action)
			}
			var same bool
			err := testdb.Connect(t, dsn).QueryRow(t.Context(), "SELECT "+change+" FROM room_profiles").Scan(&same)
			if err != nil || !same {
				t.Fatal("corrupt row was modified")
			}
		})
	}
}

func TestProfileDatabaseAC14AC16(t *testing.T) {
	dsn := seededProfile(t)
	u, _ := url.Parse(dsn)
	u.User = url.UserPassword(u.User.Username(), "diagnostic-test-marker")
	badAuth := u.String()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u.Host = l.Addr().String()
	l.Close()
	for _, test := range []struct{ value, reason string }{
		{"postgres://%diagnostic-test-marker", "INVALID_DATABASE_CONFIG"},
		{"", "INVALID_DATABASE_CONFIG"},
		{badAuth, "STORAGE_UNAVAILABLE"}, {u.String(), "STORAGE_UNAVAILABLE"},
	} {
		for _, op := range []string{"show", "init"} {
			out, err := maintenance(t, os.Args[0], test.value, op).CombinedOutput()
			expectResult(t, out, err, false, test.reason)
			if bytes.Contains(out, []byte("diagnostic-test-marker")) || bytes.Contains(out, []byte("postgres://")) || bytes.Contains(out, []byte("SQLSTATE")) {
				t.Fatal("database error leaked")
			}
		}
	}
}

func TestProfileReadTimeoutAC14(t *testing.T) {
	dsn := seededProfile(t)
	tx, err := testdb.Connect(t, dsn).Begin(t.Context())
	if err != nil {
		t.Fatal("begin failed")
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "LOCK TABLE room_profiles IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal("lock failed")
	}
	start := time.Now()
	profileCommand(t, dsn, false, "STORAGE_UNAVAILABLE", "show")
	if elapsed := time.Since(start); elapsed < 4500*time.Millisecond || elapsed > 6500*time.Millisecond {
		t.Errorf("unexpected database wait %v", elapsed)
	}
}

func renameArgs(v, title string) []string {
	return []string{"rename", "--expected-version", v, "--title", title}
}
func TestProfileRenameAC07(t *testing.T) {
	dsn := seededProfile(t)
	profileCommand(t, dsn, true, "UPDATED version=2", renameArgs("1", "周末直播")...)
	profileCommand(t, dsn, true, "UNCHANGED version=2", renameArgs("2", "周末直播")...)
	checkRow(t, dsn, "周末直播", 2)
}

func TestProfileVersionAC08(t *testing.T) {
	dsn := seededProfile(t)
	execTestSQL(t, dsn, "UPDATE room_profiles SET profile_version=2")
	for _, v := range []string{"", "0", "-1", "x", "9223372036854775808", "1", "3"} {
		t.Run("version-"+v, func(t *testing.T) {
			args := renameArgs(v, "周末直播")
			if v == "" {
				args = []string{"rename", "--title", "另一场"}
			}
			reason := "INVALID_VERSION"
			if v == "1" || v == "3" {
				reason = "VERSION_CONFLICT"
			}
			profileCommand(t, dsn, false, reason, args...)
		})
	}
	profileCommand(t, dsn, false, "VERSION_CONFLICT", renameArgs("1", "晚间直播")...)
	checkRow(t, dsn, "晚间直播", 2)
	execTestSQL(t, dsn, "UPDATE room_profiles SET profile_version=9223372036854775807")
	profileCommand(t, dsn, false, "VERSION_EXHAUSTED", renameArgs("9223372036854775807", "未生效")...)
	checkRow(t, dsn, "晚间直播", 9223372036854775807)
}

func TestProfileTitleAC09(t *testing.T) {
	dsn := seededProfile(t)
	boundary := strings.Repeat("播", 42) + "AB"
	for _, bad := range []string{boundary + "x", "", "　 ", "a\nb", "\u0080", "\u2028", "\u2029"} {
		profileCommand(t, dsn, false, "INVALID_TITLE", renameArgs("1", bad)...)
	}
	checkRow(t, dsn, "晚间直播", 1)
	profileCommand(t, dsn, true, "UPDATED", renameArgs("1", boundary)...)
	checkRow(t, dsn, boundary, 2)
}

func TestProfileRaceAC10(t *testing.T) {
	dsn := seededProfile(t)
	a := maintenance(t, os.Args[0], dsn, renameArgs("1", "周六")...)
	b := maintenance(t, os.Args[0], dsn, renameArgs("1", "周日")...)
	var x, y bytes.Buffer
	a.Stdout, a.Stderr = &x, &x
	b.Stdout, b.Stderr = &y, &y
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		a.Wait()
		t.Fatal(err)
	}
	first, second := a.Wait(), b.Wait()
	winner := "周六"
	if first != nil {
		winner = "周日"
		expectResult(t, x.Bytes(), first, false, "VERSION_CONFLICT")
		expectResult(t, y.Bytes(), second, true, "UPDATED version=2")
	} else {
		expectResult(t, x.Bytes(), first, true, "UPDATED version=2")
		expectResult(t, y.Bytes(), second, false, "VERSION_CONFLICT")
	}
	checkRow(t, dsn, winner, 2)
}

func TestProfileRenameFailureAC12AC13AC14(t *testing.T) {
	dsn := testdb.New(t)
	args := renameArgs("1", "周末")
	profileCommand(t, "", false, "INVALID_DATABASE_CONFIG", args...)
	profileCommand(t, dsn, false, "PROFILE_NOT_INITIALIZED", args...)
	initProfile(t, os.Args[0], dsn)
	execTestSQL(t, dsn, "UPDATE room_profiles SET owner_id='B'")
	profileCommand(t, dsn, false, "INVALID_PROFILE", args...)
	execTestSQL(t, dsn, "DELETE FROM room_profiles")
	profileCommand(t, dsn, false, "ROOM_NOT_FOUND", args...)
	profileCommand(t, dsn, false, "ROOM_NOT_FOUND", "show")
}
