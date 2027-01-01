package script

import (
	"strconv"
	"strings"
)

// The Monster Carnival as NPCConversationManager.java has it: the fields to pick from, the
// parties that wait in them, and the challenges between them.

// CarnivalHost is what a conversation needs of the server for the Monster Carnival. cpq1
// tells the first carnival from the second.
type CarnivalHost interface {
	// CPQFields lists the fields to pick from as the dialog's entries, "" if all are full.
	CPQFields(cpq1 bool) string
	// CPQWaitingParty returns the members of the party that waits in a field for another.
	CPQWaitingParty(cpq1 bool, field int32) ([]PartyMember, bool)
	// WhyNotCPQ and WhyNotCPQField return what is in the way, or "".
	WhyNotCPQ(cpq1 bool) string
	WhyNotCPQField(cpq1 bool, field int32) string
	// EnterCPQLobby opens a field for the player's party; ChallengeCPQ asks the party
	// that waits in it for a match. Both return what to tell the player instead, or "".
	EnterCPQLobby(cpq1 bool, field int32) string
	ChallengeCPQ(cpq1 bool, field int32) string
	// StartCPQ has the party of challenger join the player's in its lobby, and the match
	// start a while later.
	StartCPQ(challenger *Client, cpq1 bool)
	CancelCPQLobby()
}

// The texts of CPQPickRoom in constants/string/LanguageConstants.java, in English, and of
// sendCPQFields.
const (
	cpqPickRoom  = "Sign up for Monster Carnival!\r\n"
	cpqAllFull   = "Every Carnival Field is currently full. Try again later.\r\n"
	cpqHowToPlay = "#L6# How to play#l"
)

func (cm *Conversation) carnivalMethods(host CarnivalHost) methods {
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	ok := func(text string) {
		cm.send(npcTalk(cm.npc, talkSay, text, buttonsOk, 0))
	}
	describe := func(members []PartyMember) string {
		lines := make([]string, len(members))
		for n, one := range members {
			lines[n] = one.Name + " / Level " + strconv.Itoa(int(one.Level)) + " / " + jobName(one.JobID)
		}
		return "#b" + strings.Join(lines, "\r\n") + "#k"
	}
	return methods{
		"sendCPQFields": {func(cpq1 bool) {
			fields := host.CPQFields(cpq1)
			title := cpqPickRoom
			if fields == "" {
				title = cpqAllFull
			}
			if cpq1 {
				fields += cpqHowToPlay
			} else if fields == "" {
				ok(title)
				return
			}
			cm.send(npcTalk(cm.npc, talkSimple, title+"#b"+fields, nil, 0))
		}},
		"isCPQFieldWaiting": {func(cpq1 bool, field int32) bool {
			_, waiting := host.CPQWaitingParty(cpq1, field)
			return waiting
		}},
		"getCPQWaitingParty": {func(cpq1 bool, field int32) string {
			members, waiting := host.CPQWaitingParty(cpq1, field)
			if !waiting {
				return ""
			}
			return describe(members)
		}},
		"describeCPQParty": {func(party list) string {
			var members []PartyMember
			for _, one := range party {
				if h, isHandle := one.(handle); isHandle {
					if member, isMember := h.host.(memberRef); isMember {
						members = append(members, member.PartyMember)
					}
				}
			}
			return describe(members)
		}},
		"whyNotCPQ":      {func(cpq1 bool) any { return nullable(host.WhyNotCPQ(cpq1)) }},
		"whyNotCPQField": {func(cpq1 bool, field int32) any { return nullable(host.WhyNotCPQField(cpq1, field)) }},
		"enterCPQLobby": {func(cpq1 bool, field int32) {
			if no := host.EnterCPQLobby(cpq1, field); no != "" {
				ok(no)
			}
		}},
		"challengeCPQ": {func(cpq1 bool, field int32) {
			if no := host.ChallengeCPQ(cpq1, field); no != "" {
				ok(no)
			}
		}},
		"startCPQ": {func(challenger charRef, cpq1 bool) {
			if challenger.Client != nil {
				host.StartCPQ(challenger.Client, cpq1)
			}
		}},
		"cancelCPQLobby": {host.CancelCPQLobby},
	}
}
