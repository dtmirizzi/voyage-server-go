package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/character"
)

// ---- Stylist (setHair, setFace, setSkin) ----

// SetHair changes the player's hair and broadcasts the change.
// Port of scripting/npc/NPCConversationManager.java setHair.
func (t *npcTalk) SetHair(id int32) {
	t.p.Char.Hair = id
	t.p.unsaved = true
	t.s.send(statChanged(t.p, false, statValue{character.StatHair, id}))
	t.s.equipChanged()
}

// SetFace changes the player's face and broadcasts the change.
// Port of scripting/npc/NPCConversationManager.java setFace.
func (t *npcTalk) SetFace(id int32) {
	t.p.Char.Face = id
	t.p.unsaved = true
	t.s.send(statChanged(t.p, false, statValue{character.StatFace, id}))
	t.s.equipChanged()
}

// SetSkin changes the player's skin color and broadcasts the change.
// Port of scripting/npc/NPCConversationManager.java setSkin.
func (t *npcTalk) SetSkin(id int32) {
	t.p.Char.Skin = character.SkinColor(id)
	t.p.unsaved = true
	t.s.send(statChanged(t.p, false, statValue{character.StatSkin, id}))
	t.s.equipChanged()
}

// ---- Sheet (getHair, getFace, getHp, getRemainingSp, gmLevel, etc.) ----

func (t *npcTalk) Hair() int32        { return t.p.Char.Hair }
func (t *npcTalk) Face() int32        { return t.p.Char.Face }
func (t *npcTalk) HP() int32          { return t.p.Char.HP }
func (t *npcTalk) Str() int32         { return t.p.Char.Str }
func (t *npcTalk) Dex() int32         { return t.p.Char.Dex }
func (t *npcTalk) Int() int32         { return t.p.Char.Int }
func (t *npcTalk) RemainingSP() int32 { return t.p.Char.RemainingSP[t.p.Char.Job.SkillBook()] }
func (t *npcTalk) GMLevel() int32     { return int32(t.p.Char.GMLevel) }
