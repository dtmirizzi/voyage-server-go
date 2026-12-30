package channel

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
)

// The cash shop's rate coupons. Port of the coupons of net/server/Server.java, of
// net/server/task/CouponTask.java and of client/Character.java setCouponRates.
//
// Java also applies each active coupon as an item's effect. The coupons of the game data
// have no spec, so that does nothing, and is left out.

// couponStore has the table of coupons.
type couponStore interface {
	// CouponRates returns by item id what a coupon multiplies by.
	CouponRates(ctx context.Context) (map[int32]int32, error)
	// ActiveCoupons returns those in force at an hour of a day, 1 for Sunday.
	ActiveCoupons(ctx context.Context, weekday, hour int) ([]int32, error)
}

// CouponRates is the port of net/server/Server.java loadCouponRates.
func (d *DB) CouponRates(ctx context.Context) (map[int32]int32, error) {
	rows, err := d.sql.QueryContext(ctx, "SELECT couponid, rate FROM nxcoupons")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	rates := map[int32]int32{}
	for rows.Next() {
		var id, rate int32
		if err := rows.Scan(&id, &rate); err != nil {
			return nil, err
		}
		rates[id] = rate
	}
	return rates, rows.Err()
}

// ActiveCoupons is the port of the query of net/server/Server.java updateActiveCoupons.
func (d *DB) ActiveCoupons(ctx context.Context, weekday, hour int) ([]int32, error) {
	mask := 1 << weekday
	rows, err := d.sql.QueryContext(ctx,
		"SELECT couponid FROM nxcoupons WHERE (activeday & ?) = ? AND starthour <= ? AND endhour > ?", mask, mask, hour, hour)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var active []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		active = append(active, id)
	}
	return active, rows.Err()
}

type coupons struct {
	mu     sync.Mutex
	rates  map[int32]int32 // read once, as in Java
	active []int32
}

// loadCoupons finds the coupons in force now, in the GMT of config.yaml's TIMEZONE.
func (srv *Server) loadCoupons(ctx context.Context) {
	store, ok := srv.store.(couponStore)
	if !ok {
		return
	}
	c := &srv.upkeep.coupons
	c.mu.Lock()
	rates := c.rates
	c.mu.Unlock()
	if rates == nil {
		read, err := store.CouponRates(ctx)
		if err != nil {
			srv.log.Error("could not read the coupon rates", "err", err)
			return
		}
		rates = read
	}
	now := srv.now().UTC()
	active, err := store.ActiveCoupons(ctx, int(now.Weekday()-time.Sunday)+1, now.Hour())
	if err != nil {
		srv.log.Error("could not read the active coupons", "err", err)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rates, c.active = rates, active
}

// Port of client/command/commands/gm3/ToggleCouponCommand.java and of toggleCoupon in
// net/server/Server.java. It holds until the coupons are next read.
func (c *cmdCall) toggleCoupon() {
	if len(c.args) < 1 {
		c.s.send(chat.YellowTip("Syntax: !togglecoupon <itemid>"))
		return
	}
	id, err := strconv.ParseInt(c.args[0], 10, 32)
	if err != nil || !isRateCoupon(int32(id)) {
		return
	}
	held := &c.srv.upkeep.coupons
	held.mu.Lock()
	defer held.mu.Unlock()
	if i := slices.Index(held.active, int32(id)); i >= 0 {
		held.active = slices.Delete(slices.Clone(held.active), i, i+1)
	} else {
		held.active = append(held.active, int32(id))
	}
}

func isExpCoupon(itemID int32) bool { return itemID/1000 == 5211 }

// couponRates returns what the coupons that a player owns multiply its exp by, and its
// drops and mesos. It reads the inventory, so it is for the player's goroutine.
// Port of client/Character.java setActiveCoupons and activateCouponsEffects.
func (s *session) couponRates() (exp, drop int32) {
	exp, drop = 1, 1
	c := &s.srv.upkeep.coupons
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.active) == 0 {
		return exp, drop
	}
	owned := map[int32]int32{}
	for _, it := range s.player.Char.Inventory(character.InventoryCash).Items() {
		if isRateCoupon(it.ItemID) && slices.Contains(c.active, it.ItemID) {
			owned[it.ItemID]++
		}
	}
	stack := s.srv.cfg.game().UseStackCouponRates
	for id, n := range owned {
		rate := &drop
		if isExpCoupon(id) {
			rate = &exp
		}
		if stack {
			*rate *= c.rates[id] * n
		} else {
			*rate = max(*rate, c.rates[id])
		}
	}
	return exp, drop
}

// What USE_ADD_RATES_BY_LEVEL multiplies by for every 20 levels.
// Port of EXP_RATE_GAIN, MESO_RATE_GAIN and DROP_RATE_GAIN of constants/game/GameConstants.java.
var (
	expRateGain  = []int32{1, 2, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233, 377, 610}
	mesoRateGain = []int32{1, 3, 6, 10, 15, 21, 28, 36, 45, 55, 66, 78, 91, 105}
	dropRateGain = []int32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}
)

// levelRates are the player's own rates, all 1 unless USE_ADD_RATES_BY_LEVEL is on.
// Port of client/Character.java setPlayerRates.
func (s *session) levelRates() (exp, meso, drop int32) {
	if !s.srv.cfg.game().UseAddRatesByLevel {
		return 1, 1, 1
	}
	slot := min(max(int(s.player.Char.Level)/20, 0), len(expRateGain)-1)
	return expRateGain[slot], mesoRateGain[slot], dropRateGain[slot]
}

// ownRates are what the player's level and coupons multiply its world's rates by.
func (s *session) ownRates() (exp, meso, drop int32) {
	couponExp, couponDrop := s.couponRates()
	exp, meso, drop = s.levelRates()
	return exp * couponExp, meso * couponDrop, drop * couponDrop // a drop coupon raises mesos too
}

// expRate is the exp rate of the player's world with its own.
// Port of client/Character.java getExpRate.
func (s *session) expRate() int32 {
	exp, _, _ := s.ownRates()
	return int32(s.ch.World().Rates().Exp) * exp
}

// mesoRate is getMesoRate.
func (s *session) mesoRate() int32 {
	_, meso, _ := s.ownRates()
	return int32(s.ch.World().Rates().Meso) * meso
}

// dropRate is getDropRate.
func (s *session) dropRate() int32 {
	_, _, drop := s.ownRates()
	return int32(s.ch.World().Rates().Drop) * drop
}
