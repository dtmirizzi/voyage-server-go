package channel

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Hair, faces and skin colors made in Voyage-Editor, and who gives them: server/player.json
// of the customs folder, read again when it changes.
//
// Port of server/BeautyParlour.java, and of its parts of NPCTalkHandler.java and
// UseCashItemHandler.java.

var (
	_ script.BeautyHost  = (*npcTalk)(nil)
	_ script.BeautyVisit = (*beautyVisit)(nil)
)

const (
	beautyScript      = "beautyParlour"
	mapleAdministator = 9010000
)

type salon struct {
	says   string
	closed bool
	offers []script.BeautyOffer
}

type beautyCoupon struct {
	offers  []script.BeautyOffer
	fromBag bool
	at      []int32
}

type beautyOffered struct {
	names       map[int32]string // of the hair and faces of the folder
	expressions []int32          // its expression items
	salons      map[int32]salon
	coupons     map[int32]beautyCoupon
}

type beautyCache struct {
	mu     sync.Mutex
	readAt time.Time
	all    beautyOffered
}

// isOwnStyle reports whether a number is one that hair, faces and skins from the customs
// folder have.
func isOwnStyle(id int32) bool {
	return id >= 20 && id <= 99 || id >= 22050 && id < 30000 && id%100 >= 50 || id >= 35000 && id < 40000
}

// numbered are the children of a node that are named by a number, in its order.
func numbered(n *data.Node, do func(int32, *data.Node)) {
	if n == nil {
		return
	}
	var ids []int
	byID := map[int]*data.Node{}
	for _, c := range n.Children() {
		if id, err := strconv.Atoi(c.Name()); err == nil && id >= 0 && len(c.Name()) <= 8 {
			ids, byID[id] = append(ids, id), c
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		do(int32(id), byID[id])
	}
}

func beautyOffers(n *data.Node) (out []script.BeautyOffer) {
	numbered(n, func(_ int32, d *data.Node) {
		var ids []int32
		numbered(d.ChildByPath("ids"), func(_ int32, id *data.Node) {
			if v := int32(data.GetIntDefault(id, 0)); isOwnStyle(v) {
				ids = append(ids, v)
			}
		})
		if len(ids) > 0 && len(out) < 200 {
			out = append(out, script.BeautyOffer{IDs: ids, Gender: intOf(d, "gender", -1),
				Coupon: intOf(d, "coupon", 0), Meso: max(0, intOf(d, "meso", 0))})
		}
	})
	return out
}

func readBeauty(root *data.Node) beautyOffered {
	p := beautyOffered{names: map[int32]string{}, salons: map[int32]salon{}, coupons: map[int32]beautyCoupon{}}
	numbered(root.ChildByPath("names"), func(id int32, d *data.Node) { p.names[id] = data.GetStringDefault(d, "") })
	numbered(root.ChildByPath("expressions"), func(id int32, _ *data.Node) { p.expressions = append(p.expressions, id) })
	numbered(root.ChildByPath("salons"), func(id int32, d *data.Node) {
		p.salons[id] = salon{says: data.GetStringPathDefault("says", d, ""), closed: intOf(d, "closed", 0) != 0,
			offers: beautyOffers(d.ChildByPath("styles"))}
	})
	numbered(root.ChildByPath("coupons"), func(id int32, d *data.Node) {
		c := beautyCoupon{offers: beautyOffers(d.ChildByPath("styles")),
			fromBag: data.GetStringPathDefault("use", d, "bag") != "salon"}
		numbered(d.ChildByPath("at"), func(_ int32, npc *data.Node) {
			c.at = append(c.at, int32(data.GetIntDefault(npc, 0)))
		})
		p.coupons[id] = c
	})
	return p
}

// beautyOffered returns what the customs folder offers now.
func (srv *Server) beautyOffered() beautyOffered {
	book := srv.book()
	if book == nil {
		return beautyOffered{}
	}
	all, err := book.beautyOffered()
	if err != nil {
		srv.log.Warn("the customs folder's hair, faces and salons can't be read", "err", err)
	}
	return all
}

func (book *questBook) beautyOffered() (beautyOffered, error) {
	if book.customs == "" {
		return beautyOffered{}, nil
	}
	cache := &book.beauty
	cache.mu.Lock()
	defer cache.mu.Unlock()
	file := filepath.Join(book.customs, "server", "player.json")
	info, err := os.Stat(file)
	if err != nil {
		cache.all, cache.readAt = beautyOffered{}, time.Time{}
		return cache.all, nil
	}
	if at := info.ModTime(); !at.Equal(cache.readAt) {
		src, err := os.ReadFile(file)
		var root *data.Node
		if err == nil {
			root, err = data.Parse(src, "player.json")
		}
		if err != nil {
			cache.all, cache.readAt = beautyOffered{}, time.Time{}
			return cache.all, err
		}
		cache.all, cache.readAt = readBeauty(root), at
	}
	return cache.all, nil
}

// EyesOf is BeautyParlour.java eyesOf: the same face in the eye color that the item asks
// for. A face of the customs folder has digits of its own, so a number with those is the
// one worn. 0 when it isn't such a number, or there is no such color.
func (t *npcTalk) EyesOf(item int32) int32 {
	face := t.p.Char.Face
	if !isOwnStyle(face) || face >= 30000 || item < 20000 || item >= 22000 || item%100 != face%100 {
		return 0
	}
	id := face/1000*1000 + item%1000
	if t.s.srv.beautyOffered().names[id] == "" {
		return 0
	}
	return id
}

func (t *npcTalk) offersFor(all []script.BeautyOffer) (mine []script.BeautyOffer) {
	for _, o := range all {
		if o.Gender != 0 && o.Gender != 1 || o.Gender == t.Gender() {
			mine = append(mine, o)
		}
	}
	return mine
}

// couponsAt are the player's coupons that an NPC takes, in order.
func (t *npcTalk) couponsAt(npc int32) (mine []int32) {
	for item, c := range t.s.srv.beautyOffered().coupons {
		if slices.Contains(c.at, npc) && t.ItemQuantity(item, false) > 0 && len(t.offersFor(c.offers)) > 0 {
			mine = append(mine, item)
		}
	}
	slices.Sort(mine)
	return mine
}

// beautyAt reports whether the NPC has something of this for the player: styles, or a
// coupon of theirs that it takes.
func (t *npcTalk) beautyAt(npc int32) bool {
	s, ok := t.s.srv.beautyOffered().salons[npc]
	return ok && !s.closed && len(t.offersFor(s.offers)) > 0 || len(t.couponsAt(npc)) > 0
}

// beautyVisit is BeautyParlour.Visit.
type beautyVisit struct {
	t           *npcTalk
	npc, coupon int32
	usual       func()
}

// BeautyVisit is client/Character.java getBeautyVisit.
func (t *npcTalk) BeautyVisit() script.BeautyVisit {
	if t.beauty == nil {
		return nil
	}
	return t.beauty
}

func (v *beautyVisit) HasUsual() bool { return v.usual != nil }
func (v *beautyVisit) Coupon() int32  { return v.coupon }
func (v *beautyVisit) Says() string   { return v.t.s.srv.beautyOffered().salons[v.npc].says }

func (v *beautyVisit) TheUsual() {
	if v.usual != nil {
		v.usual()
	}
}

func (v *beautyVisit) Coupons() []int32 {
	if v.npc == 0 {
		return nil
	}
	return v.t.couponsAt(v.npc)
}

// Offers is what the player can choose from: the salon's own (from 0), or what a coupon
// gives.
func (v *beautyVisit) Offers(from int32) []script.BeautyOffer {
	all := v.t.s.srv.beautyOffered()
	if from == 0 {
		if s := all.salons[v.npc]; !s.closed {
			return v.t.offersFor(s.offers)
		}
		return nil
	}
	c := all.coupons[from]
	if (from != v.coupon || !c.fromBag) && !slices.Contains(c.at, v.npc) {
		return nil
	}
	return v.t.offersFor(c.offers)
}

func (v *beautyVisit) IsWearing(id int32) bool {
	c := v.t.p.Char
	switch {
	case id < 1000:
		return int32(c.Skin) == id
	case id < 30000:
		return c.Face == id
	}
	return c.Hair == id
}

func (v *beautyVisit) Give(from int32, offer script.BeautyOffer, id int32) int32 {
	t := v.t
	offered := slices.Contains(offer.IDs, id) && slices.ContainsFunc(v.Offers(from), func(o script.BeautyOffer) bool {
		return slices.Contains(o.IDs, id) && o.Coupon == offer.Coupon && o.Meso == offer.Meso
	})
	if !offered {
		return 3
	}
	item, meso := from, int32(0)
	if from == 0 {
		item, meso = offer.Coupon, offer.Meso
	}
	if item != 0 && t.ItemQuantity(item, false) < 1 {
		return 1
	}
	if t.p.Char.Meso < meso {
		return 2
	}
	if item != 0 {
		t.s.takeByID(character.ItemInventoryType(item), item, 1, true)
	}
	if meso > 0 {
		t.GainMeso(-meso)
	}
	switch {
	case id < 1000:
		t.SetSkin(id)
	case id < 30000:
		t.SetFace(id)
	default:
		t.SetHair(id)
	}
	return 0
}

// talkAtSalon opens the salon of an NPC that has something for the player, beside what
// it does otherwise, and reports whether it did.
func (s *session) talkAtSalon(game *NPCs, npc, oid int32) bool {
	t := s.npcTalk()
	if !t.beautyAt(npc) {
		return false
	}
	var usual func()
	if s.srv.adminShopOf(npc) != nil || s.srv.hasOwnScript(npc) || game.scripts.HasNPCScript(npc) ||
		s.srv.shop(npc, true) != nil || npc >= npcGachaponMin && npc <= npcGachaponMax ||
		isMapleTV(game, npc) {
		usual = func() {
			s.later(func(*Player) { // after this conversation is over
				game.scripts.RemoveClickedNPC(t.client)
				t.cooldown = time.Time{}
				s.talkToNPC(game, npc, oid)
			})
		}
	}
	t.beauty = &beautyVisit{t: t, npc: npc, usual: usual}
	game.scripts.StartNPC(t.client, npc, oid, beautyScript)
	return true
}

// useBeautyCoupon uses a coupon from the bag, and reports false when the item is none.
func (s *session) useBeautyCoupon(item int32) bool {
	coupon, ok := s.srv.beautyOffered().coupons[item]
	if !ok {
		return false
	}
	t := s.npcTalk()
	game := t.game()
	switch {
	case !coupon.fromBag:
		t.tell(1, "This coupon is used at a beauty parlour.") //nolint:misspell // Java's words
	case game != nil && !t.busy(game):
		t.beauty = &beautyVisit{t: t, coupon: item}
		game.scripts.StartNPC(t.client, mapleAdministator, -1, beautyScript)
	}
	s.enableActions()
	return true
}
