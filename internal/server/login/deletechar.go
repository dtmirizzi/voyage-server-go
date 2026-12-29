package login

import (
	"context"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The results of deleting a character.
const (
	deleteOK              = 0x00
	deleteFailed          = 0x09
	deleteWrongPIC        = 0x14
	deleteGuildLeader     = 0x16
	deletePendingTransfer = 0x1A
	deleteHasFamily       = 0x1D
)

// Port of net/server/handlers/login/DeleteCharHandler.java.
func (s *session) handleDeleteChar(ctx context.Context, p *packet.Reader) error {
	pic := p.ReadLengthPrefixedString()
	characterID := p.ReadInt()
	s.send(deleteCharResponse(characterID, s.deleteCharacter(ctx, pic, characterID)))
	return nil
}

// deleteCharacter deletes the character if it may, and returns the result. A party the
// character is in lives in its channel server's memory, which this server cannot reach;
// Java has it leave.
// Port of DeleteCharHandler.java and client/Client.java deleteCharacter.
func (s *session) deleteCharacter(ctx context.Context, pic string, characterID int32) int {
	if !s.checkPIC(pic) {
		return deleteWrongPIC
	}
	c, err := s.srv.store.CharacterDeletionChecks(ctx, characterID)
	switch {
	case err != nil:
		s.log.Error("could not check a character for deletion", "character", characterID, "err", err)
		return deleteFailed
	case c.GuildID != 0 && c.GuildRank <= 1:
		return deleteGuildLeader
	case c.FamilyID != -1 && c.FamilyMembers > 1:
		return deleteHasFamily
	case c.PendingWorldTransfer:
		return deletePendingTransfer
	}
	if _, own := s.characterWorlds[characterID]; !own {
		return deleteFailed
	}
	if err := s.srv.store.DeleteCharacter(ctx, characterID); err != nil {
		s.log.Error("could not delete a character", "character", characterID, "err", err)
		return deleteFailed
	}
	delete(s.characterWorlds, characterID)
	s.log.Info("deleted a character", "account", s.accountName, "character", characterID)
	return deleteOK
}
