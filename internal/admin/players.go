package admin

import (
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// port of Java's Row record
type playerRow struct {
	name    string
	account string
	level   int
	job     int
	mapID   int
	mapName string
	world   int
	channel int
	gm      int
	online  bool
	banned  bool
	reason  string
	seen    *int64 // epoch ms, null if never
	until   *int64 // epoch ms, null if not temp-banned
	bot     bool
}

var sorts = []string{"name", "account", "level", "job", "map", "world", "channel", "status", "seen"}

// players answers GET /api/players. Port of AdminServer.players(HttpExchange).
func (s *Server) players(r *http.Request) (map[string]any, error) {
	q := text(query(r, "q"), 30)
	status := text(query(r, "status"), 10)
	world := text(query(r, "world"), 5)
	job := text(query(r, "job"), 10)
	gm := text(query(r, "gm"), 5)
	sort := text(query(r, "sort"), 10)
	min := queryNumber(query(r, "min"))
	max := queryNumber(query(r, "max"))
	desc := query(r, "dir") == "desc"
	given := queryNumber(query(r, "size"))
	size := int(given)
	if size <= 0 {
		size = 50
	} else if size > 200 {
		size = 200
	}
	if !contains(sorts, sort) {
		sort = "status"
	}

	// Live characters: overlay from Runtime if available
	live := make(map[int32]struct{})
	var liveByName map[string]LiveCharacter
	rt := s.runtime()
	if rt != nil {
		chars := rt.OnlineCharacters()
		liveByName = make(map[string]LiveCharacter, len(chars))
		for _, c := range chars {
			live[c.ID] = struct{}{}
			liveByName[c.Name] = c
		}
	} else {
		liveByName = make(map[string]LiveCharacter)
	}

	now := time.Now().UnixMilli()
	var all []playerRow

	if s.db == nil {
		// No database: return empty
		all = []playerRow{}
	} else {
		rows, err := s.db.Query(`
			SELECT c.id, c.name, c.level, c.job, c.map, c.world, c.gm,
				c.lastLogoutTime, c.createdate,
				a.name, a.banned, a.banreason, a.tempban, a.bot
			FROM characters c
			JOIN accounts a ON a.id = c.accountid
		`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		for rows.Next() {
			var id int32
			var name, accountName string
			var level, job, mapID, world, gm int
			var lastLogout, createDate sql.NullTime
			var banned int
			var banReason sql.NullString
			var tempBan sql.NullTime
			var bot int
			if err := rows.Scan(&id, &name, &level, &job, &mapID, &world, &gm,
				&lastLogout, &createDate,
				&accountName, &banned, &banReason, &tempBan, &bot); err != nil {
				return nil, err
			}

			_, isOnline := live[id]
			var until *int64
			isBanned := banned == 1
			if !isBanned && tempBan.Valid && tempBan.Time.UnixMilli() > now {
				v := tempBan.Time.UnixMilli()
				until = &v
				isBanned = true
			}
			reason := ""
			if isBanned && banReason.Valid {
				reason = banReason.String
			}

			if isOnline {
				lc := liveByName[name]
				if lc.Busy { // what was last saved
					lc.Level, lc.Job, lc.MapName = int32(level), int32(job), s.loadMapName(int(lc.MapID))
				}
				all = append(all, playerRow{
					name:    name,
					account: accountName,
					level:   int(lc.Level),
					job:     int(lc.Job),
					mapID:   int(lc.MapID),
					mapName: lc.MapName,
					world:   lc.World,
					channel: lc.Channel,
					gm:      int(lc.GM),
					online:  true,
					banned:  isBanned,
					reason:  reason,
					seen:    nil,
					until:   until,
					bot:     bot == 1,
				})
			} else {
				var seen *int64
				if lastLogout.Valid {
					if !createDate.Valid || !lastLogout.Time.Before(createDate.Time) {
						v := lastLogout.Time.UnixMilli()
						seen = &v
					}
				}
				all = append(all, playerRow{
					name:    name,
					account: accountName,
					level:   level,
					job:     job,
					mapID:   mapID,
					mapName: s.loadMapName(mapID),
					world:   world,
					channel: 0,
					gm:      gm,
					online:  false,
					banned:  isBanned,
					reason:  reason,
					seen:    seen,
					until:   until,
					bot:     bot == 1,
				})
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	// Filter
	q = strings.ToLower(q)
	var filtered []playerRow
	for _, r := range all {
		nameLow := strings.ToLower(r.name)
		accLow := strings.ToLower(r.account)
		if q != "" && !strings.Contains(nameLow, q) && !strings.Contains(accLow, q) {
			continue
		}
		switch status {
		case "online":
			if !r.online {
				continue
			}
		case "offline":
			if r.online {
				continue
			}
		case "banned":
			if !r.banned {
				continue
			}
		}
		if world != "" && world != strconv.Itoa(r.world) {
			continue
		}
		if job != "" && job != jobClass(r.job) {
			continue
		}
		switch gm {
		case "yes":
			if r.gm <= 0 {
				continue
			}
		case "no":
			if r.gm > 0 {
				continue
			}
		}
		if min > 0 && r.level < int(min) {
			continue
		}
		if max > 0 && r.level > int(max) {
			continue
		}
		filtered = append(filtered, r)
	}

	// Sort
	sortFn := func(a, b playerRow) int {
		switch sort {
		case "name":
			return cmp(strings.ToLower(a.name), strings.ToLower(b.name))
		case "account":
			return cmp(strings.ToLower(a.account), strings.ToLower(b.account))
		case "level":
			return cmpInt(a.level, b.level)
		case "job":
			return cmp(strings.ToLower(jobName(a.job)), strings.ToLower(jobName(b.job)))
		case "map":
			if c := cmp(strings.ToLower(a.mapName), strings.ToLower(b.mapName)); c != 0 {
				return c
			}
			return cmpInt(a.mapID, b.mapID)
		case "world":
			return cmpInt(a.world, b.world)
		case "channel":
			return cmpInt(a.channel, b.channel)
		case "seen":
			if a.online && !b.online {
				return 1
			}
			if !a.online && b.online {
				return -1
			}
			if a.seen == nil && b.seen == nil {
				return 0
			}
			if a.seen == nil {
				return -1
			}
			if b.seen == nil {
				return 1
			}
			return cmpInt64(*a.seen, *b.seen)
		default: // "status"
			return statusOrder(a) - statusOrder(b)
		}
	}
	// Ties go by name, ascending whichever way the column is sorted.
	sortSlice(filtered, func(a, b playerRow) int {
		c := sortFn(a, b)
		if desc {
			c = -c
		}
		if c == 0 {
			c = cmp(strings.ToLower(a.name), strings.ToLower(b.name))
		}
		return c
	}, false)

	// Paginate
	pages := int(math.Max(1, float64((len(filtered)+size-1)/size)))
	page := int(math.Min(math.Max(0, float64(queryNumber(query(r, "page")))), float64(pages-1)))
	start := page * size
	end := start + size
	if end > len(filtered) {
		end = len(filtered)
	}
	pageRows := filtered[start:end]

	list := make([]map[string]any, 0, len(pageRows))
	for _, p := range pageRows {
		list = append(list, map[string]any{
			"name":    p.name,
			"account": p.account,
			"level":   p.level,
			"job":     jobName(p.job),
			"map":     p.mapID,
			"mapName": p.mapName,
			"world":   worldName(p.world),
			"channel": p.channel,
			"gm":      p.gm,
			"online":  p.online,
			"banned":  p.banned,
			"reason":  p.reason,
			"seen":    p.seen,
			"until":   p.until,
			"bot":     p.bot,
		})
	}

	// Build world list
	worldSet := make(map[int]struct{})
	if rt != nil {
		for _, w := range rt.StatusInfo().Worlds {
			worldSet[w.ID] = struct{}{}
		}
	}
	for _, p := range all {
		worldSet[p.world] = struct{}{}
	}
	worldIDs := sortedKeys(worldSet)
	worlds := make([]map[string]any, 0, len(worldIDs))
	for _, id := range worldIDs {
		worlds = append(worlds, map[string]any{
			"id":   id,
			"name": worldName(id),
		})
	}

	onlineCount := 0
	bannedCount := 0
	for _, p := range all {
		if p.online {
			onlineCount++
		}
		if p.banned {
			bannedCount++
		}
	}

	return map[string]any{
		"characters": len(all),
		"online":     onlineCount,
		"banned":     bannedCount,
		"total":      len(filtered),
		"page":       page,
		"size":       size,
		"worlds":     worlds,
		"players":    list,
	}, nil
}

// statusOrder returns 0 for online, 1 for offline, 2 for banned.
func statusOrder(r playerRow) int {
	if r.online {
		return 0
	}
	if r.banned {
		return 2
	}
	return 1
}

// port of AdminServer.jobName
func jobName(id int) string {
	// Port of Java's Job.getById(name()) -> words(name())
	j := id % 1000
	name := ""
	switch {
	case j == 0:
		name = "beginner"
	case j/100 == 1:
		name = "warrior"
	case j/100 == 2:
		name = "magician"
	case j/100 == 3:
		name = "bowman"
	case j/100 == 4:
		name = "thief"
	case j/100 == 5:
		name = "pirate"
	case j/100 == 9:
		name = "gm"
	case id >= 1000 && id < 2000:
		name = "noblesse"
	case id >= 2000 && id < 3000:
		name = "legend"
	default:
		return ""
	}
	return words(name)
}

// port of AdminServer.jobClass
func jobClass(id int) string {
	branch := id % 1000
	if branch == 0 {
		return "beginner"
	}
	switch branch / 100 {
	case 1:
		return "warrior"
	case 2:
		return "magician"
	case 3:
		return "bowman"
	case 4:
		return "thief"
	case 5:
		return "pirate"
	case 9:
		return "gm"
	default:
		return ""
	}
}

// port of AdminServer.worldName
func worldName(id int) string {
	// Port of GameConstants.WORLD_NAMES
	names := []string{"Scania", "Bera", "Broa", "Windia", "Khaini", "Bellocan", "Mardia", "Kradia",
		"Yellonde", "Demethos", "Galicia", "El Nido", "Zenith", "Arcenia", "Justice", "Chaos",
		"Renas", "Resistance"}
	if id >= 0 && id < len(names) {
		return names[id]
	}
	return strconv.Itoa(id)
}

// port of AdminServer.words: capitalize first letter, replace _ with space
func words(s string) string {
	if s == "" {
		return s
	}
	s = strings.ReplaceAll(strings.ToLower(s), "_", " ")
	r := []rune(s)
	r[0] = []rune(strings.ToUpper(string(r[0])))[0]
	return string(r)
}

// port of AdminServer.span: "1 minute", "90 minutes", "2 hours", "3 days"
func span(minutes int64) string {
	if minutes <= 0 {
		return "0 minutes"
	}
	var n int64
	var unit string
	if minutes%1440 == 0 {
		n = minutes / 1440
		unit = "day"
	} else if minutes%60 == 0 {
		n = minutes / 60
		unit = "hour"
	} else {
		n = minutes
		unit = "minute"
	}
	if n == 1 {
		return fmt.Sprintf("%d %s", n, unit)
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// port of AdminServer.nameIn
func nameIn(body map[string]any) (string, error) {
	name, _ := body["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 13 {
		return "", wireError("Which character?")
	}
	return name, nil
}

// port of AdminServer.text
func text(s string, most int) string {
	t := strings.TrimSpace(s)
	if len(t) > most {
		t = t[:most]
	}
	return t
}

// queryNumber extracts a number from a query parameter.
func queryNumber(s string) int64 {
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// query extracts a query parameter value.
func query(r *http.Request, key string) string {
	return r.URL.Query().Get(key)
}

// contains reports whether s is in list.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// cmp compares two strings.
func cmp(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// cmpInt compares two ints.
func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// cmpInt64 compares two int64s.
func cmpInt64(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// sortSlice sorts a slice with a comparison function, optionally reversed.
func sortSlice(list []playerRow, less func(a, b playerRow) int, desc bool) {
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			c := less(list[i], list[j])
			if desc {
				c = -c
			}
			if c > 0 {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
}

// sortedKeys returns sorted int keys from a set.
func sortedKeys(set map[int]struct{}) []int {
	out := make([]int, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sortInts(out)
	return out
}

// sortInts sorts a slice of ints.
func sortInts(s []int) {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[i] > s[j] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

// loadMapName returns a map's name, or "" without SetPlaceNames.
func (s *Server) loadMapName(mapID int) string {
	if s.places == nil {
		return ""
	}
	return s.places(int32(mapID))
}
