package server

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/bots"
	"github.com/yetone/alma/server-go/internal/cron"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodechild"
)

// restingCronServer is a launch on a computer with no routine yet: Node idle
// and the scheduler not started.
func restingCronServer(t *testing.T) *Server {
	t.Helper()
	db, dir := openBotsServerTestDB(t)
	t.Setenv("ALMA_USER_DATA_DIR", dir)
	t.Setenv("TZ", "UTC")
	c := &cron.Service{Now: time.Now, WSURL: func() string { return "ws://example.invalid/ws/threads" },
		GoOps: func(string, *jsonx.Object) (*jsonx.Object, bool, error) { return nil, false, nil }}
	t.Cleanup(c.Stop)
	return &Server{
		cfg: Config{DataDir: dir}, db: db, Cron: c,
		Child:   nodechild.New(nodechild.Config{Lazy: true}),
		nodeEnv: []string{"TZ=UTC"},
		Bots:    bots.NewOrchestrator(bots.NewRegistry(func() *sql.DB { return db }, dir)),
	}
}

// The first bot hired on a computer that never had a routine gets its
// routines: they were lost, the scheduler resting until something asks.
func TestFirstRoutinesOfABotStartTheScheduler(t *testing.T) {
	s := restingCronServer(t)
	bot := &bots.BotProfile{ID: "bot_1", Slug: "magpie-devops", Name: "Lin"}
	rs := []bots.PositionRoutine{
		{Title: "Check the release", Schedule: "0 10 * * *", Task: "Look."},
		{Title: "Look at CI", Schedule: "0 18 * * 1-5", Task: "Look."},
	}
	if err := s.addBotRoutines(context.Background(), bot, rs, func(i int) bool { return i == 0 }); err != nil {
		t.Fatal(err)
	}
	if got := s.Cron.BotRoutines("bot_1"); len(got) != 2 {
		t.Fatalf("%d routines, want 2: %v", len(got), got)
	}
	if !s.nodeIdle() {
		t.Fatal("Node was woken for it")
	}
}

// So does a bot that may text first, whose check-in is a routine; a bot that
// may not leaves the scheduler resting.
func TestFirstCheckInOfABotStartsTheScheduler(t *testing.T) {
	s := restingCronServer(t)
	ctx := context.Background()
	b, err := s.Bots.Registry.CreateBot(ctx, bots.CreateBotInput{Name: "Lin"})
	if err != nil {
		t.Fatal(err)
	}
	s.syncBotCheckIns(ctx)
	if s.Cron.Started() {
		t.Fatal("started for no routine")
	}
	on := true
	if _, err := s.Bots.Registry.UpdateBot(ctx, b.ID, bots.UpdateBotInput{Proactive: &on}); err != nil {
		t.Fatal(err)
	}
	s.syncBotCheckIns(ctx)
	if got := s.Cron.BotRoutines(b.ID); len(got) != 1 {
		t.Fatalf("%d routines, want the check-in: %v", len(got), got)
	}
}
