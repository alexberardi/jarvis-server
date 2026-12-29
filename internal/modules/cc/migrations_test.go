package cc

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

var expectedTables = []string{
	"cc_skills", "cc_display_config", "cc_display_ack", "cc_display_assets", "cc_connectors", "cc_mcp_tokens", "cc_account_signins", "cc_provider_scopes", "cc_house_rules",
	"cc_test_install_runs",
	"cc_test_install_events", "cc_node_package_stores", "cc_channel_links", "cc_channel_providers", "cc_channel_outbox",
	"cc_camera_streams", "cc_camera_capabilities", "cc_porch_cameras", "cc_porch_events", "cc_faces_households", "cc_faces_people", "cc_face_embeddings", "cc_face_sightings", "cc_faces_members",
	"cc_checkin_members", "cc_checkin_items",
	"cc_boards", "cc_board_selection",
	"cc_thread_messages",                                       // one thread per member (ALWAYS-ON.md G3)
	"cc_node_board_tiles",                                      // each node's last board tiles (PACKAGE-TILES.md P4)
	"cc_node_secrets_status",                                   // which package secrets each node has set (SETUP-PARITY.md item 2)
	"cc_addon_checks",                                          // an add-on's passed check per person (SETUP-PARITY.md item 3)
	"cc_tile_data",                                             // package tile data cache (PACKAGE-TILES.md P5)
	"cc_recorded_sensors", "cc_readings", "cc_readings_hourly", // sensor history for charts (CHART-TILES.md C2-C4)
	// 05 nodes
	"cc_nodes", "cc_node_tasks", "cc_node_adapters", "cc_adapter_jobs", "cc_provisioning_tokens", "cc_settings_requests",
	"cc_settings_snapshots", "cc_request_traces",
	// 07 smart home
	"cc_rooms", "cc_devices", "cc_device_scan_requests", "cc_device_list_requests",
	"cc_config_pushes", "cc_auth_sessions", "cc_bluetooth_scan_requests", "cc_bluetooth_pair_requests",
	// 04 memory
	"cc_user_memories", "cc_conversation_transcripts", "cc_person_characterizations",
	// 08 routines and schedules
	"cc_routines", "cc_schedules", "cc_routine_seeds",
	// 09 errands
	"cc_errand_plans", "cc_workflows",
	// 10 signals, attention, proposals
	"cc_signals", "cc_proposal_suppressions", "cc_attention_events", "cc_attention_deliveries",
	"cc_automation_actions", "cc_reaction_claims",
	// 11 phone
	"cc_phone_contacts", "cc_phone_call_sessions", "cc_phone_inbound_calls", // 00300
	// 12 packages
	"cc_package_install_requests", "cc_test_install_requests",
	// 13 mobile
	"cc_callback_jobs",
	// autonomy (docs/autonomy/PLAN.md)
	"cc_autonomy_events", "cc_tool_rules",
	// prompts as text (plan P2)
	"cc_household_prompts",
	// watches (autonomy P2)
	"cc_watches", "cc_goals",
	// computer control (plan P3)
	"cc_computer_approvals", "cc_taught_workflows", "cc_recordings", "cc_computer_runs",
}

// Cut by decisions in docs/cc/QUESTIONS.md; they must never come back by accident.
var cutTables = []string{
	"cc_active_adapter", "cc_adapter_history", "cc_adapter_proposals", "cc_adapter_training_state",
	"cc_attention_source_tiers", "cc_attention_consents", "cc_attention_feedback",
	"cc_routine_executions", "cc_prompt_provider_install_requests",
	"cc_service_configs", "cc_settings",
}

func migrated(t *testing.T) *db.DB {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, "cc", Migrations()); err != nil {
		t.Fatal(err)
	}
	return d
}

func tables(t *testing.T, q *sql.DB) []string {
	t.Helper()
	rows, err := q.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 'cc\_%' ESCAPE '\'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBaselineTables(t *testing.T) {
	d := migrated(t)
	got := tables(t, d.Read)
	for _, want := range expectedTables {
		if !slices.Contains(got, want) {
			t.Errorf("missing table %s", want)
		}
	}
	for _, cut := range cutTables {
		if slices.Contains(got, cut) {
			t.Errorf("cut table %s exists", cut)
		}
	}
	if len(got) != len(expectedTables) {
		t.Errorf("got %d cc tables %v, want %d", len(got), got, len(expectedTables))
	}
}

func TestBaselineForeignKeys(t *testing.T) {
	d := migrated(t)
	rows, err := d.Read.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign_key_check reported violations")
	}
	// Every FK must name an existing parent table and column (foreign_key_check only sees rows).
	for _, tbl := range expectedTables {
		fks, err := d.Read.Query(`SELECT "table", "to" FROM pragma_foreign_key_list(?)`, tbl)
		if err != nil {
			t.Fatal(err)
		}
		for fks.Next() {
			var parent, col string
			if err := fks.Scan(&parent, &col); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := d.Read.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, parent, col).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 1 {
				t.Errorf("%s: FK to missing %s.%s", tbl, parent, col)
			}
		}
		fks.Close()
	}
}

func TestBaselineDecisionColumns(t *testing.T) {
	d := migrated(t)
	has := func(tbl, col string) bool {
		var n int
		if err := d.Read.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, tbl, col).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	for _, c := range [][2]string{
		{"cc_node_tasks", "reset_token"},               // D10
		{"cc_settings_requests", "include_values"},     // D40 05.Q8
		{"cc_settings_requests", "user_id"},            // D40 05.Q8
		{"cc_phone_call_sessions", "in_call_at"},       // D40 11.Q6
		{"cc_package_install_requests", "verified_at"}, // D39
		{"cc_test_install_requests", "verified_at"},    // D39, applied to the ported test install
		{"cc_request_traces", "user_id"},               // D20
		{"cc_errand_plans", "expires_at"},              // D40 09.Q6 draft TTL
	} {
		if !has(c[0], c[1]) {
			t.Errorf("missing %s.%s", c[0], c[1])
		}
	}
	for _, c := range [][2]string{
		{"cc_nodes", "api_key"}, {"cc_nodes", "adapter_hash"},
		{"cc_schedules", "title"},
		{"cc_errand_plans", "routine_slug"}, {"cc_errand_plans", "cursor"}, {"cc_errand_plans", "results_json"},
		{"cc_phone_contacts", "overlay_json"}, {"cc_phone_call_sessions", "constraints"},
	} {
		if has(c[0], c[1]) {
			t.Errorf("cut column %s.%s exists", c[0], c[1])
		}
	}
}

// The attention TTL cleanup deletes events and relies on the FK cascade (doc 10 §7).
func TestAttentionCascadeAndNodeDelete(t *testing.T) {
	d := migrated(t)
	ctx := context.Background()
	err := d.Tx(ctx, func(tx *sql.Tx) error {
		for _, s := range []string{
			`INSERT INTO cc_attention_events (id, household_id, source, category, title) VALUES ('e1', 'h', 's', 'c', 't')`,
			`INSERT INTO cc_attention_deliveries (id, event_id, household_id, rung) VALUES ('d1', 'e1', 'h', 'inbox')`,
			`INSERT INTO cc_rooms (id, household_id, name, normalized_name) VALUES ('r1', 'h', 'Kitchen', 'kitchen')`,
			`INSERT INTO cc_nodes (node_id, room, room_id, household_id) VALUES ('n1', 'kitchen', 'r1', 'h')`,
			`INSERT INTO cc_node_tasks (id, node_id, kind) VALUES ('t1', 'n1', 'factory_reset')`,
			`INSERT INTO cc_request_traces (id, conversation_id, request_type, source, node_id, total_duration_ms, spans_json) VALUES ('tr1', 'c', 'stt', 'node', 'n1', 1.5, '[]')`,
			`DELETE FROM cc_attention_events`,
			`DELETE FROM cc_rooms`,
		} {
			if _, err := tx.Exec(s); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	count := func(q string) int {
		var n int
		if err := d.Read.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM cc_attention_deliveries`); n != 0 {
		t.Errorf("deliveries not cascaded: %d", n)
	}
	if n := count(`SELECT count(*) FROM cc_nodes WHERE room_id IS NULL`); n != 1 {
		t.Errorf("node room_id not set null")
	}
	if _, err := d.Write.Exec(`DELETE FROM cc_nodes`); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM cc_node_tasks`); n != 0 {
		t.Errorf("node tasks not cascaded: %d", n)
	}
	if n := count(`SELECT count(*) FROM cc_request_traces WHERE node_id IS NULL`); n != 1 {
		t.Errorf("trace node_id not set null")
	}
}

func TestBaselineChecks(t *testing.T) {
	d := migrated(t)
	for _, bad := range []string{
		`INSERT INTO cc_schedules (id, household_id, intent, next_fire_at, state, created_at, updated_at) VALUES ('s', 'h', 'i', 'x', 'paused', 'x', 'x')`,
		`INSERT INTO cc_phone_contacts (id, household_id, name, normalized_name, number, source, created_at, updated_at) VALUES ('c', 'h', 'n', 'n', '+1', 'web', 'x', 'x')`,
		`INSERT INTO cc_user_memories (household_id, content, embedding) VALUES ('h', 'c', x'00')`,
	} {
		if _, err := d.Write.Exec(bad); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
	var ts string
	if err := d.Write.QueryRow(`INSERT INTO cc_routines (id, household_id, slug, name) VALUES ('r', 'h', 's', 'n') RETURNING created_at`).Scan(&ts); err != nil {
		t.Fatal(err)
	}
	if len(ts) != len("2026-10-06T12:00:00.000Z") || ts[10] != 'T' || ts[len(ts)-1] != 'Z' {
		t.Errorf("default timestamp %q is not ISO-8601 UTC", ts)
	}
}

func TestBaselineRerun(t *testing.T) {
	d := migrated(t)
	// Re-running is a no-op.
	if err := db.Migrate(context.Background(), d, "cc", Migrations()); err != nil {
		t.Fatal(err)
	}
	st, err := db.Status(context.Background(), d, "cc", Migrations())
	if err != nil {
		t.Fatal(err)
	}
	if st.Current < 1 || st.Pending != 0 {
		t.Fatalf("status %+v", st)
	}
}

// Simple routines reached main with version 360 before the Forge events change.
// Upgrading that database must keep its saved instructions and add the events table.
func TestMigrationsAfterSimpleRoutines(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(Migrations(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name > "00360_simple_routines.sql" || strings.HasSuffix(name, "_test_install_events.sql") {
			continue
		}
		data, err := fs.ReadFile(Migrations(), name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: data}
	}
	if err := db.Migrate(ctx, d, "cc", before); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`INSERT INTO cc_routines (id, household_id, slug, name, mode, utterance)
		VALUES ('r', 'h', 'hello', 'Hello', 'simple', 'Say hello')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d, "cc", Migrations()); err != nil {
		t.Fatal(err)
	}
	var mode, utterance string
	if err := d.Read.QueryRow(`SELECT mode, utterance FROM cc_routines WHERE id = 'r'`).Scan(&mode, &utterance); err != nil {
		t.Fatal(err)
	}
	if mode != "simple" || utterance != "Say hello" {
		t.Fatalf("routine changed during upgrade: mode=%q utterance=%q", mode, utterance)
	}
	if !slices.Contains(tables(t, d.Read), "cc_test_install_events") {
		t.Fatal("upgrade did not add Forge test events")
	}
	st, err := db.Status(ctx, d, "cc", Migrations())
	if err != nil || st.Pending != 0 {
		t.Fatalf("migration status: %+v, %v", st, err)
	}
}

// A pre-merge Forge dev build also called its migration 360. Its history must be
// corrected to 370 before upgrading, without recreating or dropping the event data.
func TestMigrationsAfterForgeVersionRepair(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(Migrations(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name >= "00360" && name != "00370_test_install_events.sql" {
			continue
		}
		data, err := fs.ReadFile(Migrations(), name)
		if err != nil {
			t.Fatal(err)
		}
		before[strings.Replace(name, "00370_", "00360_", 1)] = &fstest.MapFile{Data: data}
	}
	if err := db.Migrate(ctx, d, "cc", before); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`
		INSERT INTO cc_routines (id, household_id, slug, name) VALUES ('r', 'h', 'hello', 'Hello');
		INSERT INTO cc_nodes (node_id, room) VALUES ('n', 'room');
		INSERT INTO cc_test_install_requests (id, node_id, household_id, share_code, package_name, created_at, expires_at)
		VALUES ('t', 'n', 'h', 'share', 'package', 'now', 'later');
		INSERT INTO cc_test_install_events (request_id, kind, event, created_at) VALUES ('t', 'log', 'keep me', 'now');
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`UPDATE goose_cc SET version_id = 370 WHERE version_id = 360 AND is_applied = 1`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d, "cc", Migrations()); err != nil {
		t.Fatal(err)
	}
	var mode, utterance, event string
	if err := d.Read.QueryRow(`SELECT mode, utterance FROM cc_routines WHERE id = 'r'`).Scan(&mode, &utterance); err != nil {
		t.Fatal(err)
	}
	if mode != "advanced" || utterance != "" {
		t.Fatalf("old routine changed: mode=%q utterance=%q", mode, utterance)
	}
	if err := d.Read.QueryRow(`SELECT event FROM cc_test_install_events WHERE request_id = 't'`).Scan(&event); err != nil || event != "keep me" {
		t.Fatalf("event lost: %q, %v", event, err)
	}
}

func TestBaselineDownRemovesEverything(t *testing.T) {
	d := migrated(t)
	ctx := context.Background()
	store, err := database.NewStore(database.DialectSQLite3, "goose_cc")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider("", d.Write, Migrations(), goose.WithStore(store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := tables(t, d.Read); len(got) != 0 {
		t.Fatalf("tables left after down: %v", got)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestToolRuleTargetsMigration: 00250 rebuilds cc_tool_rules with a target; the rules from before
// keep their id and get target ”, and Down keeps those and drops the ones with a target.
func TestToolRuleTargetsMigration(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store, err := database.NewStore(database.DialectSQLite3, "goose_cc")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider("", d.Write, Migrations(), goose.WithStore(store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 240); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO cc_tool_rules (id, household_id, scope_kind, scope_id, tool, effect, note, updated_by, updated_at)
		VALUES (41, 'hh-1', 'watch', 'wt_1', 'notify', 'allow', 'kept', 7, '2026-10-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 250); err != nil {
		t.Fatal(err)
	}
	var (
		target, note string
		ub           int64
	)
	if err := d.Read.QueryRowContext(ctx, `SELECT target, note, updated_by FROM cc_tool_rules WHERE id = 41 AND scope_id = 'wt_1' AND tool = 'notify' AND effect = 'allow'`).
		Scan(&target, &note, &ub); err != nil {
		t.Fatal(err)
	}
	if target != "" || note != "kept" || ub != 7 {
		t.Fatalf("after up: target %q note %q updated_by %d", target, note, ub)
	}
	// The same tool with two targets is two rows; a duplicate (tool, target) is refused.
	ins := `INSERT INTO cc_tool_rules (household_id, scope_kind, scope_id, tool, target, effect, updated_at)
		VALUES ('hh-1', 'watch', 'wt_1', 'notify', ?, 'block', 'x')`
	if _, err := d.Write.ExecContext(ctx, ins, "site:example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, ins, "site:example.com"); err == nil {
		t.Fatal("duplicate (tool, target) accepted")
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO cc_tool_rules (household_id, tool, effect, updated_at) VALUES ('hh-1', 't', 'maybe', 'x')`); err == nil {
		t.Fatal("effect CHECK lost in the rebuild")
	}
	if _, err := p.DownTo(ctx, 240); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	rows, err := d.Read.QueryContext(ctx, `SELECT id FROM cc_tool_rules`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if !slices.Equal(ids, []int64{41}) {
		t.Fatalf("after down: ids %v, want [41]", ids)
	}
	if slices.Contains(tables(t, d.Read), "cc_computer_approvals") {
		t.Fatal("cc_computer_approvals left after down")
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestComputerRunsMigration: 00270 creates cc_computer_runs with its state and target checks and
// defaults; Down drops it.
func TestComputerRunsMigration(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store, err := database.NewStore(database.DialectSQLite3, "goose_cc")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider("", d.Write, Migrations(), goose.WithStore(store))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 270); err != nil {
		t.Fatal(err)
	}
	ins := `INSERT INTO cc_computer_runs (id, household_id, node_id, goal, target, state, created_at, updated_at)
		VALUES (?, 'hh-1', 'n1', 'order soap', ?, ?, 'x', 'x')`
	if _, err := d.Write.ExecContext(ctx, ins, "cr_1", "browser", "running"); err != nil {
		t.Fatal(err)
	}
	var (
		history string
		stop    int
		rounds  int
	)
	if err := d.Read.QueryRowContext(ctx, `SELECT history, stop_requested, rounds FROM cc_computer_runs WHERE id = 'cr_1'`).
		Scan(&history, &stop, &rounds); err != nil {
		t.Fatal(err)
	}
	if history != "[]" || stop != 0 || rounds != 0 {
		t.Fatalf("defaults: history %q stop %d rounds %d", history, stop, rounds)
	}
	if _, err := d.Write.ExecContext(ctx, ins, "cr_2", "browser", "maybe"); err == nil {
		t.Fatal("state CHECK missing")
	}
	if _, err := d.Write.ExecContext(ctx, ins, "cr_3", "phone", "running"); err == nil {
		t.Fatal("target CHECK missing")
	}
	if _, err := p.DownTo(ctx, 260); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(tables(t, d.Read), "cc_computer_runs") {
		t.Fatal("cc_computer_runs left after down")
	}
}

// Morning Briefing's seeded shortcut phrases are dropped (check-in Q7); a household's own
// phrases, and other routines, are kept.
func TestMorningBriefingShortcutMigration(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	const target = "20261216204145_morning_briefing_no_shortcut.sql"
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(Migrations(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if name := entry.Name(); name < target {
			data, err := fs.ReadFile(Migrations(), name)
			if err != nil {
				t.Fatal(err)
			}
			before[name] = &fstest.MapFile{Data: data}
		}
	}
	if err := db.Migrate(ctx, d, "cc", before); err != nil {
		t.Fatal(err)
	}
	seeded := `["morning briefing","daily briefing","give me my briefing","what's happening today","catch me up","daily update"]`
	for _, r := range [][3]string{
		{"a", "morning_briefing", seeded},
		{"b", "morning_briefing", `[ "morning briefing", "daily briefing", "give me my briefing", "what's happening today", "catch me up", "daily update" ]`},
		{"c", "morning_briefing", `["brief me"]`},
		{"d", "good_morning", seeded},
	} {
		if _, err := d.Write.Exec(`INSERT INTO cc_routines (id, household_id, slug, name, trigger_phrases)
			VALUES (?, ?, ?, 'R', ?)`, r[0], "hh-"+r[0], r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, d, "cc", Migrations()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"a": "[]", "b": "[]", "c": `["brief me"]`, "d": seeded} {
		var got string
		if err := d.Read.QueryRow(`SELECT trigger_phrases FROM cc_routines WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("routine %s: %s, want %s", id, got, want)
		}
	}
}

// TestStandingTasksMigration: 20261223031500 lets cc_tool_rules hold schedule-scoped rules (ids
// and the other scopes kept, CHECKs intact) and adds cc_errand_plans.schedule_id; Down drops the
// schedule rules and the column.
func TestStandingTasksMigration(t *testing.T) {
	const version = 20261223031500
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store, err := database.NewStore(database.DialectSQLite3, "goose_cc")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider("", d.Write, Migrations(), goose.WithStore(store), goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, version-1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO cc_tool_rules (id, household_id, scope_kind, scope_id, tool, target, effect, note, updated_by, updated_at)
		VALUES (41, 'hh-1', 'goal', 'gl_1', 'notify', 'site:example.com', 'allow', 'kept', 7, '2026-10-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO cc_tool_rules (household_id, scope_kind, scope_id, tool, effect, updated_at)
		VALUES ('hh-1', 'schedule', 'sch_1', 'quick_search', 'allow', 'x')`); err == nil {
		t.Fatal("schedule scope accepted before the migration")
	}
	if _, err := p.UpTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	var target, note string
	if err := d.Read.QueryRowContext(ctx, `SELECT target, note FROM cc_tool_rules WHERE id = 41 AND scope_kind = 'goal'`).Scan(&target, &note); err != nil ||
		target != "site:example.com" || note != "kept" {
		t.Fatalf("kept row: %q %q %v", target, note, err)
	}
	ins := `INSERT INTO cc_tool_rules (household_id, scope_kind, scope_id, tool, effect, updated_at) VALUES ('hh-1', ?, 'sch_1', 'quick_search', ?, 'x')`
	if _, err := d.Write.ExecContext(ctx, ins, "schedule", "allow"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, ins, "schedule", "allow"); err == nil {
		t.Fatal("UNIQUE lost in the rebuild")
	}
	if _, err := d.Write.ExecContext(ctx, ins, "nonsense", "allow"); err == nil {
		t.Fatal("scope_kind CHECK lost in the rebuild")
	}
	if _, err := d.Write.ExecContext(ctx, `UPDATE cc_errand_plans SET schedule_id = 'sch_1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, version-1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_tool_rules`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("after down: %d rules %v, want only the goal's", n, err)
	}
	if _, err := d.Write.ExecContext(ctx, `UPDATE cc_errand_plans SET schedule_id = 'x'`); err == nil {
		t.Fatal("schedule_id left after down")
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
}
