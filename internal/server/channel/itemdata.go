package channel

import (
	"math"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
)

// itemUse is what using, trading and dropping an item needs of its data.
// Port of those caches of server/ItemInformationProvider.java, and of server/StatEffect.java
// for items.
type itemUse struct {
	known           bool
	price           int32   // -1 for one that is worth nothing
	unitPrice       float64 // of a star or bullet, for recharging
	dropRestricted  bool    // it vanishes when dropped
	bindsOnEquip    bool    // isUntradeableOnEquip
	karma           bool    // isKarmaAble
	accountShared   bool    // isAccountRestricted
	slot            string  // the part of the body, "" if it is not worn
	consumeOnPickup bool
	meso            int32 // in a bag of mesos

	// scrolls and skill books
	success, cursed int32   // percent
	scrolls         []int32 // the only equipment it is for; none for any
	masterLevel     int32
	reqSkillLevel   int32
	skills          []int32

	// what catches a monster
	catches, gives, catchDelay, catchHP int32

	// pet food
	pets     []int32
	tameness int32

	effect itemEffect
}

// itemEffect is what an item does to who uses it.
type itemEffect struct {
	hp, mp   int16
	hpR, mpR float64 // of the most the character can have
	duration int32   // of its buff in milliseconds, -1 for none
	moveTo   int32   // a map, noMap for the nearest town, -1 for none
	fatigue  int32   // for the mount
}

// itemBooks is a GameData that has the data of items.
type itemBooks interface{ itemBook() *questBook }

func (n *NPCs) itemBook() *questBook   { return n.book }
func (a *Assets) itemBook() *questBook { return a.book() }

// book returns the data of items, or nil if this server has none. It reads files, so nothing
// may be asked of it while holding srv.mu.
func (srv *Server) book() *questBook {
	if d, ok := srv.data.(itemBooks); ok {
		return d.itemBook()
	}
	return nil
}

// random returns a number from 0 to below n, and 0 for an n that leaves no choice.
func (srv *Server) random(n int32) int32 {
	if n <= 1 {
		return 0
	}
	if game, ok := srv.data.(*NPCs); ok && game.random != nil {
		return game.random(n)
	}
	return rand.Int32N(n)
}

// use returns what is known of using an item.
func (b *questBook) use(itemID int32) itemUse {
	if b == nil { // no item data
		return itemUse{price: -1, effect: itemEffect{duration: -1, moveTo: -1}}
	}
	use, _ := b.uses.get(itemID, func() (itemUse, error) {
		n := b.item(itemID)
		if n == nil {
			return itemUse{price: -1, effect: itemEffect{duration: -1, moveTo: -1}}, nil
		}
		get := func(name string, def int) int32 { return int32(data.GetIntConvertPath("info/"+name, n, def)) }
		u := itemUse{
			known:          true,
			price:          get("price", -1),
			dropRestricted: get("tradeBlock", 0) == 1 || get("accountSharable", 0) == 1 || get("quest", 0) == 1,
			bindsOnEquip:   get("equipTradeBlock", 0) > 0,
			karma:          get("tradeAvailable", 0) > 0,
			accountShared:  get("accountSharable", 0) == 1,
			slot:           data.GetStringPathDefault("info/islot", n, ""),
			meso:           get("meso", -1),
			success:        get("success", 0),
			cursed:         get("cursed", 0),
			masterLevel:    get("masterLevel", 0),
			reqSkillLevel:  get("reqSkillLevel", 0),
			catches:        get("mob", 0),
			gives:          get("create", 0),
			catchDelay:     get("useDelay", 0),
			catchHP:        get("mobHP", 0),
			tameness:       1,
			effect:         itemEffect{duration: -1, moveTo: -1},
		}
		if unit := n.ChildByPath("info/unitPrice"); unit != nil {
			u.unitPrice = roundedUnitPrice(data.GetDoubleDefault(unit, 0), 5)
		}
		if req := n.ChildByPath("req"); req != nil {
			for _, c := range req.Children() {
				u.scrolls = append(u.scrolls, int32(data.GetIntConvert(c, 0)))
			}
		}
		if skills := n.ChildByPath("info/skill"); skills != nil {
			for i := range skills.ChildCount() {
				id := int32(data.GetIntConvertPath(strconv.Itoa(i), skills, 0))
				if id == 0 {
					break
				}
				u.skills = append(u.skills, id)
			}
		}
		for _, name := range []string{"spec/consumeOnPickup", "specEx/consumeOnPickup"} {
			u.consumeOnPickup = u.consumeOnPickup || data.GetIntConvertPath(name, n, 0) == 1
		}
		if spec := n.ChildByPath("spec"); spec != nil {
			for _, c := range spec.Children() {
				if _, err := strconv.Atoi(c.Name()); err == nil {
					u.pets = append(u.pets, int32(data.GetIntConvert(c, 0)))
				}
			}
			u.tameness = int32(data.GetIntConvertPath("inc", spec, 1))
		}
		spec := n.ChildByPath("specEx")
		if spec == nil {
			spec = n.ChildByPath("spec")
		}
		if spec != nil {
			of := func(name string, def int) int { return data.GetIntConvertPath(name, spec, def) }
			u.effect = itemEffect{
				hp: int16(of("hp", 0)), mp: int16(of("mp", 0)),
				hpR: float64(of("hpR", 0)) / 100, mpR: float64(of("mpR", 0)) / 100,
				duration: int32(of("time", -1)), moveTo: int32(of("moveTo", -1)), fatigue: int32(of("incFatigue", 0)),
			}
		}
		return u, nil
	})
	return use
}

// roundedUnitPrice rounds the price of one star to a sum of halves, quarters and so on.
// Port of server/ItemInformationProvider.java getRoundedUnitPrice.
func roundedUnitPrice(price float64, most int) float64 {
	whole := math.Floor(price)
	fract := price - whole
	if fract == 0 {
		return whole
	}
	mask, last, cur := 0.0, 0.0, 1.0
	i := 1
	for ; i <= most; i++ {
		last = cur
		cur /= 2
		if fract == cur {
			break
		}
		if fract > cur {
			mask += cur
			fract -= cur
		}
	}
	if i > most {
		last, cur = cur, 0
	}
	if math.Abs(fract-cur) < math.Abs(fract-last) {
		return whole + mask + cur
	}
	return whole + mask + last
}

// sellPrice returns what a shop pays for some of an item, -1 for nothing.
// Port of server/ItemInformationProvider.java getPrice.
func (u itemUse) sellPrice(itemID int32, quantity int16) int32 {
	switch {
	case u.price == -1:
		return -1
	case character.IsRechargeable(itemID):
		return u.price + int32(math.Ceil(float64(quantity)*u.unitPrice))
	}
	return u.price * int32(quantity)
}

// skillFor returns the skill that a book teaches a job, 0 for none.
// Port of server/ItemInformationProvider.java getSkillStats.
func (u itemUse) skillFor(job character.Job) int32 {
	for _, id := range u.skills {
		if id/10000 == int32(job) {
			return id
		}
	}
	return 0
}

// bodySlots are the places where each kind of equipment is worn.
// Port of constants/inventory/EquipSlot.java.
var bodySlots = map[string][]int16{
	"Cp": {-1}, "HrCp": {-1}, "Af": {-2}, "Ay": {-3}, "Ae": {-4}, "Ma": {-5}, "MaPn": {-5}, "Pn": {-6}, "So": {-7},
	"GlGw": {-8}, "Gv": {-8}, "Sr": {-9}, "Si": {-10}, "Wp": {-11}, "WpSi": {-11}, "WpSp": {-11},
	"Ri": {-12, -13, -15, -16}, "Pe": {-17}, "Tm": {-18}, "Sd": {-19}, "Me": {-49}, "Be": {-50},
}

// fitsSlot reports whether equipment can be worn in a slot. Cash equipment can go anywhere.
// Port of constants/inventory/EquipSlot.java isAllowed.
func fitsSlot(kind string, slot int16, cash bool) bool {
	return slot < 0 && (cash || slices.Contains(bodySlots[kind], slot))
}

// twoHanded reports whether a weapon leaves no hand for a shield.
// Port of server/ItemInformationProvider.java isTwoHanded and getWeaponType.
func twoHanded(itemID int32) bool {
	kind := itemID / 10000 % 100
	return kind >= 40 && kind <= 49
}

// isUntradeable is the port of client/inventory/Item.java isUntradeable.
func (srv *Server) isUntradeable(it *character.Item) bool {
	return it.Flag&character.FlagUntradeable != 0 ||
		srv.book().use(it.ItemID).dropRestricted && (!hasKarma(it) || srv.isCash(it.ItemID))
}

// karmaFlag marks an item that may be traded once.
// Port of client/inventory/manipulator/KarmaManipulator.java getKarmaFlag.
func karmaFlag(it *character.Item) int16 {
	if it.Equip != nil {
		return character.FlagKarmaEquip
	}
	return character.FlagKarmaUse
}

func hasKarma(it *character.Item) bool { return it.Flag&karmaFlag(it) != 0 }
