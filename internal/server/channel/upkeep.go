package channel

// upkeep is what the server's periodic care of players and their things keeps.
type upkeep struct {
	mounts, pets hungers
	coupons      coupons
}
