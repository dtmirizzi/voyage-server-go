package channel

// The methods of an eventPlayer that the owner of the player carries out, one for each of
// script.Player, script.Sheet and script.ItemUser.

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

func (e *eventPlayer) AddItem(a0 script.ItemStack, a1 bool, a2 int64) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.AddItem(a0, a1, a2) })
	return r0
}

func (e *eventPlayer) BlockPortal(a0 string) {
	e.do(func(t *npcTalk) { t.BlockPortal(a0) })
}

func (e *eventPlayer) BroadcastToMap(a0 []byte) {
	e.do(func(t *npcTalk) { t.BroadcastToMap(a0) })
}

func (e *eventPlayer) CanHoldAfterRemoving(a0 script.ItemStack, a1 int32, a2 int32) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.CanHoldAfterRemoving(a0, a1, a2) })
	return r0
}

func (e *eventPlayer) CanHoldAll(a0 []script.ItemStack) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.CanHoldAll(a0) })
	return r0
}

func (e *eventPlayer) ChangeMap(a0 int32) {
	e.do(func(t *npcTalk) { t.ChangeMap(a0) })
}

func (e *eventPlayer) ChangeMapToPortal(a0 int32, a1 int32) {
	e.do(func(t *npcTalk) { t.ChangeMapToPortal(a0, a1) })
}

func (e *eventPlayer) ChangeMapToPortalName(a0 int32, a1 string) {
	e.do(func(t *npcTalk) { t.ChangeMapToPortalName(a0, a1) })
}

func (e *eventPlayer) ContainsAreaInfo(a0 int16, a1 string) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.ContainsAreaInfo(a0, a1) })
	return r0
}

func (e *eventPlayer) FlushDelayedQuestUpdates() {
	e.do(func(t *npcTalk) { t.FlushDelayedQuestUpdates() })
}

func (e *eventPlayer) ForceCompleteQuest(a0 int32, a1 int32) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.ForceCompleteQuest(a0, a1) })
	return r0
}

func (e *eventPlayer) ForceStartQuest(a0 int32, a1 int32) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.ForceStartQuest(a0, a1) })
	return r0
}

func (e *eventPlayer) GainExp(a0 int32) {
	e.do(func(t *npcTalk) { t.GainExp(a0) })
}

func (e *eventPlayer) GainFame(a0 int32) {
	e.do(func(t *npcTalk) { t.GainFame(a0) })
}

func (e *eventPlayer) GainMeso(a0 int32) {
	e.do(func(t *npcTalk) { t.GainMeso(a0) })
}

func (e *eventPlayer) Gender() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Gender() })
	return r0
}

func (e *eventPlayer) GetAreaInfo(a0 int16) (r0 string) {
	e.do(func(t *npcTalk) { r0 = t.GetAreaInfo(a0) })
	return r0
}

func (e *eventPlayer) HaveItemWithID(a0 int32, a1 bool) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.HaveItemWithID(a0, a1) })
	return r0
}

func (e *eventPlayer) IsPartyLeader() (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.IsPartyLeader() })
	return r0
}

func (e *eventPlayer) ItemQuantity(a0 int32, a1 bool) (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.ItemQuantity(a0, a1) })
	return r0
}

func (e *eventPlayer) JobID() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.JobID() })
	return r0
}

func (e *eventPlayer) Level() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Level() })
	return r0
}

func (e *eventPlayer) MapContainsNPC(a0 int32) (r0 bool) {
	e.do(func(t *npcTalk) { r0 = t.MapContainsNPC(a0) })
	return r0
}

func (e *eventPlayer) MapID() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.MapID() })
	return r0
}

func (e *eventPlayer) Meso() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Meso() })
	return r0
}

func (e *eventPlayer) PlayerCount(a0 int32) (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.PlayerCount(a0) })
	return r0
}

func (e *eventPlayer) QuestExpRate() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.QuestExpRate() })
	return r0
}

func (e *eventPlayer) QuestMesoRate() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.QuestMesoRate() })
	return r0
}

func (e *eventPlayer) QuestNoRecord(a0 int32) (r0 script.QuestStatus) {
	e.do(func(t *npcTalk) { r0 = t.QuestNoRecord(a0) })
	return r0
}

func (e *eventPlayer) QuestProgress(a0 int32, a1 int32) (r0 string) {
	e.do(func(t *npcTalk) { r0 = t.QuestProgress(a0, a1) })
	return r0
}

func (e *eventPlayer) QuestStatus(a0 int32) (r0 script.QuestStatus) {
	e.do(func(t *npcTalk) { r0 = t.QuestStatus(a0) })
	return r0
}

func (e *eventPlayer) RaiseQuestMobCount(a0 int32) {
	e.do(func(t *npcTalk) { t.RaiseQuestMobCount(a0) })
}

func (e *eventPlayer) RemoveEquipped(a0 int32, a1 int32) {
	e.do(func(t *npcTalk) { t.RemoveEquipped(a0, a1) })
}

func (e *eventPlayer) RemoveItem(a0 int32, a1 int32) {
	e.do(func(t *npcTalk) { t.RemoveItem(a0, a1) })
}

func (e *eventPlayer) ResetAllQuestProgress(a0 int32) {
	e.do(func(t *npcTalk) { t.ResetAllQuestProgress(a0) })
}

func (e *eventPlayer) ResetQuestProgress(a0 int32, a1 int32) {
	e.do(func(t *npcTalk) { t.ResetQuestProgress(a0, a1) })
}

func (e *eventPlayer) SaveLocation(a0 string) {
	e.do(func(t *npcTalk) { t.SaveLocation(a0) })
}

func (e *eventPlayer) SavedLocation(a0 string) (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.SavedLocation(a0) })
	return r0
}

func (e *eventPlayer) SetCS(a0 bool) {
	e.do(func(t *npcTalk) { t.SetCS(a0) })
}

func (e *eventPlayer) SetNPCCooldown(a0 time.Time) {
	e.do(func(t *npcTalk) { t.SetNPCCooldown(a0) })
}

func (e *eventPlayer) SetQuestProgress(a0 int32, a1 int32, a2 string) {
	e.do(func(t *npcTalk) { t.SetQuestProgress(a0, a1, a2) })
}

func (e *eventPlayer) UnblockPortal(a0 string) {
	e.do(func(t *npcTalk) { t.UnblockPortal(a0) })
}

func (e *eventPlayer) UpdateAreaInfo(a0 int16, a1 string) {
	e.do(func(t *npcTalk) { t.UpdateAreaInfo(a0, a1) })
}

func (e *eventPlayer) WarpEveryone(a0 int32) {
	e.do(func(t *npcTalk) { t.WarpEveryone(a0) })
}

func (e *eventPlayer) Dex() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Dex() })
	return r0
}

func (e *eventPlayer) Face() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Face() })
	return r0
}

func (e *eventPlayer) GMLevel() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.GMLevel() })
	return r0
}

func (e *eventPlayer) HP() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.HP() })
	return r0
}

func (e *eventPlayer) Hair() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Hair() })
	return r0
}

func (e *eventPlayer) Int() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Int() })
	return r0
}

func (e *eventPlayer) RemainingSP() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.RemainingSP() })
	return r0
}

func (e *eventPlayer) Str() (r0 int32) {
	e.do(func(t *npcTalk) { r0 = t.Str() })
	return r0
}

func (e *eventPlayer) CancelItem(a0 int32) {
	e.do(func(t *npcTalk) { t.CancelItem(a0) })
}

func (e *eventPlayer) UseItem(a0 int32) {
	e.do(func(t *npcTalk) { t.UseItem(a0) })
}
