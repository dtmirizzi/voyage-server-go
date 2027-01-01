package login

import (
	"fmt"
	"path/filepath"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// Looks is how a new character is to look, and what it is to wear.
type Looks struct {
	Job, Gender              int
	Face, Hair, Skin         int32 // Hair includes its color, the last digit
	Top, Bottom, Shoes, Wear int32 // Wear is the weapon
}

// The lists of MakeCharInfo.img, by their names there.
const (
	looksFace   = "0"
	looksHair   = "1"
	looksColor  = "2"
	looksSkin   = "3"
	looksTop    = "4"
	looksBottom = "5"
	looksShoes  = "6"
	looksWeapon = "7"
)

// LoadLooks reads what a new character may look like from Etc/MakeCharInfo.img below the
// assets, and returns the check of it.
// Port of client/creator/MakeCharInfoValidator.java and MakeCharInfo.java.
func LoadLooks(assets string) (func(Looks) bool, error) {
	provider, err := data.NewProvider(filepath.Join(assets, "Etc"))
	if err != nil {
		return nil, fmt.Errorf("login: the looks of new characters: %w", err)
	}
	root, err := provider.GetData("MakeCharInfo.img")
	if err != nil {
		return nil, fmt.Errorf("login: the looks of new characters: %w", err)
	}
	return func(l Looks) bool { return validLooks(root, l) }, nil
}

func validLooks(root *data.Node, l Looks) bool {
	path := map[int]string{0: "Info/Char", 1000: "PremiumChar", 2000: "OrientChar"}[l.Job]
	if path == "" {
		return false
	}
	if l.Gender == 0 {
		path += "Male"
	} else {
		path += "Female"
	}
	info := root.ChildByPath(path)
	if info == nil {
		return false
	}
	has := func(list string, id int32) bool {
		if n := info.ChildByPath(list); n != nil {
			for _, c := range n.Children() {
				if data.GetIntConvert(c, -1) == int(id) {
					return true
				}
			}
		}
		return false
	}
	return has(looksFace, l.Face) && has(looksHair, l.Hair-l.Hair%10) && has(looksColor, l.Hair%10) &&
		has(looksSkin, l.Skin) && has(looksTop, l.Top) && has(looksBottom, l.Bottom) &&
		has(looksShoes, l.Shoes) && has(looksWeapon, l.Wear)
}
