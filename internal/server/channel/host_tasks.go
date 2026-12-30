package channel

import (
	"context"
	"database/sql"
	"sync"
	"time"
)

// The server's scheduled tasks. Port of net/server/Server.java initializeTimelyTasks and of
// the schedules in the constructor of net/server/world/World.java.
//
// Not here, as they have their own timers or are not ported: respawns, autosaves, diseases,
// weddings and party searches have theirs. TimeoutTask, which drops a
// client that has sent nothing for an hour, cannot happen here: the idle ping of
// session.loop drops one that stays silent for less than a minute.

// timedTask is something done again and again: first after delay, then every so often.
type timedTask struct {
	name         string
	delay, every time.Duration
	run          func(context.Context)
}

// The intervals. RANKING_INTERVAL, MAP_DAMAGE_OVERTIME_INTERVAL and
// MAP_DAMAGE_OVERTIME_COUNT are those of config.yaml.
const (
	mtsSettleEvery     = time.Minute
	rankingListEvery   = 5 * time.Minute // RankingCommandTask
	rankingColumnEvery = time.Hour       // RankingLoginTask
	dueyFredrickEvery  = time.Hour
	invitationEvery    = 30 * time.Second
	serverMessageEvery = 10 * time.Second
	merchantEvery      = 10 * time.Minute
	mapDamageEvery     = 2500 * time.Millisecond
	mapDamageCount     = 2
	itemExpiryEvery    = time.Minute // Character.java expirationTask
	newYearRemindEvery = time.Hour   // NewYearCardRecord.java startNewYearCardTask
)

// untilNextHour is the port of Server.java getTimeLeftForNextHour, in the GMT of
// config.yaml's TIMEZONE.
func untilNextHour(now time.Time) time.Duration {
	now = now.UTC()
	return now.Truncate(time.Hour).Add(time.Hour).Sub(now)
}

// untilNextDay is the port of Server.java getTimeLeftForNextDay.
func untilNextDay(now time.Time) time.Duration {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC).Sub(now)
}

func (srv *Server) timedTasks(now time.Time) []timedTask {
	plain := func(run func()) func(context.Context) { return func(context.Context) { run() } }
	columns := rankingColumnEvery
	if ms := srv.cfg.game().RankingInterval; ms > 0 {
		columns = time.Duration(ms) * time.Millisecond
	}
	tasks := []timedTask{
		{"mts", mtsSettleEvery, mtsSettleEvery, srv.settleMTS},
		{"ranking list", 0, rankingListEvery, srv.loadRankingList},
		{"ranking columns", untilNextHour(now), columns, srv.rankColumns()},
		{"duey and fredrick", untilNextHour(now), dueyFredrickEvery, func(ctx context.Context) {
			srv.expireFredrick(ctx)
			srv.expireParcels(ctx)
		}},
		{"invitations", invitationEvery, invitationEvery, plain(srv.expireInvitations)},
		{"server message", serverMessageEvery, serverMessageEvery, plain(srv.restoreServerMessages)},
		{"hired merchants", merchantEvery, merchantEvery, srv.runMerchantSchedule},
		{"map damage", mapDamageEvery, mapDamageEvery, plain(srv.damageByMaps)},
		{"item expiry", itemExpiryEvery, itemExpiryEvery, plain(srv.expireEveryonesItems)},
		{"family reset", untilNextDay(now), 24 * time.Hour, srv.resetFamiliesDaily},
		{"new year cards", 0, newYearRemindEvery, srv.remindNewYearCards},
		{"coupons", untilNextHour(now), time.Duration(srv.cfg.game().CouponInterval) * time.Millisecond, srv.loadCoupons},
		{"mount tiredness", hungerEvery, hungerEvery, plain(srv.tireMounts)},
		{"pet hunger", hungerEvery, hungerEvery, plain(srv.starvePets)},
	}
	if srv.cfg.game().UseDailyExpeditions {
		tasks = append(tasks, timedTask{"boss log", untilNextDay(now), 24 * time.Hour, srv.resetBossLog})
	}
	if srv.cfg.game().UseMapOwnership {
		tasks = append(tasks, timedTask{"map ownership", lawnCheckEvery, lawnCheckEvery, srv.expireLawns})
	}
	if srv.cfg.game().UseFishing {
		tasks = append(tasks, timedTask{"fishing", fishingEvery, fishingEvery, srv.runFishing})
	}
	if srv.cfg.game().UseExpGainLog {
		tasks = append(tasks, timedTask{"exp log", expLogEvery, expLogEvery, srv.flushExpLog})
	}
	return tasks
}

// scheduler runs the tasks while any channel is served.
type scheduler struct {
	mu       sync.Mutex
	channels int
	stop     context.CancelFunc
	done     *sync.WaitGroup
}

// startTasks starts the tasks, unless another channel has, and returns what a channel calls
// when it closes. The last one to close ends them.
func (srv *Server) startTasks() func() {
	t := &srv.tasks
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.channels++; t.channels == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		t.stop, t.done = cancel, new(sync.WaitGroup)
		// the coupons in force are known before anyone is served, as after Server.java init
		load, done := context.WithTimeout(ctx, workTimeout)
		srv.loadCoupons(load)
		if srv.cfg.game().UseDailyExpeditions {
			srv.resetBossLog(load) // Server.java init
		}
		done()
		for _, task := range srv.timedTasks(srv.now()) {
			t.done.Go(func() { srv.repeat(ctx, task) })
		}
	}
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.channels--; t.channels == 0 {
			t.stop()
			t.done.Wait()
			last, done := context.WithTimeout(context.Background(), workTimeout)
			defer done()
			srv.flushExpLog(last) // ExpLogger.java stopExpLogger
		}
	}
}

// repeat runs a task until ctx is done.
func (srv *Server) repeat(ctx context.Context, task timedTask) {
	timer := time.NewTimer(task.delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					srv.log.Error("panic in a scheduled task", "task", task.name, "panic", r)
				}
			}()
			work, cancel := context.WithTimeout(ctx, workTimeout)
			defer cancel()
			task.run(work)
		}()
		timer.Reset(task.every)
	}
}

// sqlDB is the server's database, or nil with a store of another kind.
func (srv *Server) sqlDB() *sql.DB {
	if db := srv.socialDB(); db != nil {
		return db.sql
	}
	return nil
}

// everyone returns the players that are in the world.
func (srv *Server) everyone() []*member {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return append([]*member(nil), srv.players...)
}

// settleMTS ends the auctions, requests and listings whose time is up.
// Port of net/server/channel/handlers/MTSHandler.java settle.
func (srv *Server) settleMTS(ctx context.Context) {
	mtsLock.Lock()
	defer mtsLock.Unlock()
	c := &mtsCall{ctx: ctx, store: economyOf(srv).store, now: srv.now().UnixMilli()}
	c.settle(srv.log)
}
