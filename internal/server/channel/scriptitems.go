package channel

import "github.com/dtmirizzi/voyage-go/internal/script"

// Scripts give the player the effect of items with cm.useItem, without them having one.
var _ script.ItemUser = (*npcTalk)(nil)

// UseItem does to the player what an item does: its HP and MP, its way home and its buff.
// Of buffs only the plain stats are ported, see skills.go.
// Port of server/StatEffect.java applyTo, as scripting/AbstractPlayerInteraction.java
// useItem calls it.
func (t *npcTalk) UseItem(id int32) {
	t.ApplyItemEffect(id)
}

// ApplyItemEffect is UseItem, and reports whether the item could do what it does.
func (t *npcTalk) ApplyItemEffect(id int32) bool {
	book := t.s.srv.book()
	if book == nil || !t.s.applyItem(book.use(id).effect) {
		return false
	}
	t.s.useItemBuff(id)
	return true
}

// CancelItem ends the buff of an item.
// Port of scripting/AbstractPlayerInteraction.java cancelItem.
func (t *npcTalk) CancelItem(id int32) {
	t.s.cancelBuffs(func(b *buff) bool { return b.source == -id })
}
