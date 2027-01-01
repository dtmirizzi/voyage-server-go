package main

import (
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

const fixturePassword = "evalpass1"

var passHash = func() string {
	h, err := bcrypt.GenerateFromPassword([]byte(fixturePassword), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	return string(h)
}()

type Item struct {
	ID    int
	Inv   int // -1 equipped, 1 equip, 2 use, 3 setup, 4 etc, 5 cash
	Pos   int
	Qty   int
	Equip map[string]int // columns of inventoryequipment
	Pet   bool
}

type Quest struct {
	ID, Status int
}

type Skill struct{ ID, Level, Master int }

// Char is the starting state of the player a scenario drives.
type Char struct {
	Cols   map[string]any // columns of characters over the defaults
	Items  []Item
	Skills []Skill
	Quests []Quest
}

type Fixture struct {
	Char
	AccountID, CharID int32
	Account, Name     string
	Channel           int
}

func (f *Fixture) hwid() [4]byte {
	v := uint32(f.AccountID)
	return [4]byte{0x10, byte(v >> 16), byte(v >> 8), byte(v)}
}
func (f *Fixture) macs() string {
	return fmt.Sprintf("00-11-22-%02X-%02X-%02X", byte(f.AccountID>>16), byte(f.AccountID>>8), byte(f.AccountID))
}
func (f *Fixture) host() string {
	h := f.hwid()
	return fmt.Sprintf("00112233%04X_%02X%02X%02X%02X", uint16(f.AccountID), h[0], h[1], h[2], h[3])
}

var fixtureSeq atomic.Int32

// EVAL_SEQ starts the numbering elsewhere, so a scenario can be traced while a run goes on.
func init() {
	n, _ := strconv.Atoi(os.Getenv("EVAL_SEQ"))
	fixtureSeq.Store(int32(n))
}

func newFixture(c Char, channel int) *Fixture {
	n := fixtureSeq.Add(1)
	return &Fixture{
		Char: c, AccountID: 10000 + n, CharID: 20000 + n, Channel: channel,
		Account: fmt.Sprintf("eacc%d", n), Name: fmt.Sprintf("Ev%s", letters(n)),
	}
}

func letters(n int32) string {
	s := ""
	for i := 0; i < 5; i++ {
		s += string(rune('a' + n%26))
		n /= 26
	}
	return s
}

type DB struct {
	*sql.DB
	cols map[string][]string // table -> columns to compare
	key  map[string]string   // table -> where clause
}

// keyColumns says how a table's rows are tied to a fixture.
var keyColumns = map[string]string{
	"accounts": "id = @a", "characters": "accountid = @a", "area_info": "charid = @c",
	"bosslog_daily": "characterid = @c", "bosslog_weekly": "characterid = @c", "buddies": "characterid = @c",
	"cooldowns": "charid = @c", "eventstats": "characterid = @c", "famelog": "characterid = @c",
	"family_character": "cid = @c", "family_entitlement": "charid = @c", "fredstorage": "cid = @c",
	"gifts": "`to` = @c", "inventorymerchant": "characterid = @c", "keymap": "characterid = @c",
	"medalmaps": "characterid = @c", "monsterbook": "charid = @c", "namechanges": "characterid = @c",
	"mts_cart": "cid = @c", "mts_items": "seller = @c", "newyear": "senderid = @c",
	"playerdiseases": "charid = @c", "questprogress": "characterid = @c", "queststatus": "characterid = @c",
	"quickslotkeymapped": "accountid = @a", "savedlocations": "characterid = @c",
	"skillmacros": "characterid = @c", "skills": "characterid = @c", "storages": "accountid = @a",
	"trocklocations": "characterid = @c", "wishlists": "charid = @c", "worldtransfers": "characterid = @c",
	"inventoryitems":     "characterid = @c OR accountid = @a",
	"inventoryequipment": "inventoryitemid IN (SELECT inventoryitemid FROM inventoryitems WHERE characterid = @c OR accountid = @a)",
	"pets":               "petid IN (SELECT petid FROM inventoryitems WHERE characterid = @c)",
	"rings":              "partnerChrId = @c", "hwidaccounts": "accountid = @a", "notes": "`from` = @n OR `to` = @n",
	"guilds": "leader = @c", "bbs_threads": "postercid = @c", "bbs_replies": "postercid = @c",
	"dueypackages": "ReceiverId = @c OR SenderName = @n", "reports": "reporterid = @c",
}

// volatile columns differ between runs by nature.
var volatile = map[string]bool{
	"ip": true, "macs": true, "hwid": true, "lastlogin": true, "createdat": true, "createdate": true,
	"inventoryitemid": true, "queststatusid": true, "partnerRingId": true, "petid": true,
}

func openDB(dsn string) (*DB, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(16)
	d := &DB{DB: db, cols: map[string][]string{}}
	rows, err := db.Query(`SELECT table_name, column_name, data_type, extra FROM information_schema.columns
		WHERE table_schema = DATABASE() ORDER BY table_name, ordinal_position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t, c, typ, extra string
		if err := rows.Scan(&t, &c, &typ, &extra); err != nil {
			return nil, err
		}
		if _, ok := keyColumns[t]; !ok {
			continue
		}
		auto := strings.Contains(extra, "auto_increment") && !(t == "characters" || t == "accounts")
		if auto || volatile[c] && !(t == "pets" && c == "name") {
			continue
		}
		expr := "`" + c + "`"
		if typ == "timestamp" || typ == "datetime" {
			// only whether it is recent, unset or something else
			expr = fmt.Sprintf("CASE WHEN `%s` IS NULL THEN 'null' WHEN ABS(TIMESTAMPDIFF(HOUR, `%s`, NOW())) < 48 THEN 'now' ELSE DATE(`%s`) END", c, c, c)
		}
		d.cols[t] = append(d.cols[t], c+"\x00"+expr)
	}
	return d, rows.Err()
}

func (d *DB) seed(f *Fixture) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO accounts (id, name, password, pin, pic, tos, gender, birthday, nxCredit, maplePoint, nxPrepaid, hwid, createdat)
		VALUES (?, ?, ?, '0000', '000000', 1, 0, '2000-01-01', 100000, 100000, 100000, '', '2020-01-01')`,
		f.AccountID, f.Account, passHash); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	cols := map[string]any{
		"id": f.CharID, "accountid": f.AccountID, "world": 0, "name": f.Name, "level": 10, "job": 0,
		"str": 50, "dex": 20, "`int`": 10, "luk": 10, "hp": 500, "mp": 300, "maxhp": 500, "maxmp": 300,
		"meso": 100000, "map": 100000000, "hair": 30000, "face": 20000, "createdate": "2020-01-01 00:00:00",
	}
	for k, v := range f.Cols {
		if k == "int" {
			k = "`int`"
		}
		cols[k] = v
	}
	var names []string
	for k := range cols {
		names = append(names, k)
	}
	sort.Strings(names)
	var args []any
	for _, k := range names {
		args = append(args, cols[k])
	}
	q := "INSERT INTO characters (" + strings.Join(names, ",") + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
	if _, err := tx.Exec(q, args...); err != nil {
		return fmt.Errorf("character: %w", err)
	}
	for _, it := range f.Items {
		qty := max(it.Qty, 1)
		petid := int64(-1)
		if it.Pet {
			res, err := tx.Exec("INSERT INTO pets (petid, name, level, closeness, fullness, summoned, flag) VALUES (?, 'Pal', 10, 100, 50, 0, 0)",
				int(f.CharID)*10+it.Pos)
			if err != nil {
				return fmt.Errorf("pet: %w", err)
			}
			if _, err := res.RowsAffected(); err != nil {
				return err
			}
			petid = int64(f.CharID)*10 + int64(it.Pos)
		}
		res, err := tx.Exec(`INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration, giftFrom)
			VALUES (1, ?, ?, ?, ?, ?, '', ?, 0, -1, '')`, f.CharID, it.ID, it.Inv, it.Pos, qty, petid)
		if err != nil {
			return fmt.Errorf("item: %w", err)
		}
		if it.Inv == -1 || it.Inv == 1 {
			iid, _ := res.LastInsertId()
			names := []string{"inventoryitemid"}
			args := []any{iid}
			eq := map[string]int{"upgradeslots": 7}
			for k, v := range it.Equip {
				eq[k] = v
			}
			for k, v := range eq {
				names = append(names, "`"+k+"`")
				args = append(args, v)
			}
			q := "INSERT INTO inventoryequipment (" + strings.Join(names, ",") + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
			if _, err := tx.Exec(q, args...); err != nil {
				return fmt.Errorf("equip: %w", err)
			}
		}
	}
	for _, sk := range f.Skills {
		if _, err := tx.Exec(`INSERT INTO skills (skillid, characterid, skilllevel, masterlevel, expiration) VALUES (?,?,?,?,-1)`,
			sk.ID, f.CharID, sk.Level, sk.Master); err != nil {
			return fmt.Errorf("skill: %w", err)
		}
	}
	for _, qu := range f.Quests {
		if _, err := tx.Exec(`INSERT INTO queststatus (characterid, quest, status, time, expires, forfeited, completed, info) VALUES (?,?,?,0,0,0,0,0)`,
			f.CharID, qu.ID, qu.Status); err != nil {
			return fmt.Errorf("quest: %w", err)
		}
	}
	return tx.Commit()
}

func (d *DB) waitLoggedOut(account int32) {
	for i := 0; i < 60; i++ {
		var v int
		if err := d.QueryRow("SELECT loggedin FROM accounts WHERE id = ?", account).Scan(&v); err != nil || v == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
}

// dump is every row that belongs to the fixture, one string each, sorted.
func (d *DB) dump(f *Fixture) (map[string][]string, error) {
	out := map[string][]string{}
	for t, cols := range d.cols {
		var exprs []string
		for _, c := range cols {
			exprs = append(exprs, c[strings.IndexByte(c, 0)+1:])
		}
		where := strings.NewReplacer("@a", fmt.Sprint(f.AccountID), "@c", fmt.Sprint(f.CharID), "@n", "'"+f.Name+"'").Replace(keyColumns[t])
		rows, err := d.Query("SELECT " + strings.Join(exprs, ",") + " FROM `" + t + "` WHERE " + where)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		for rows.Next() {
			vals := make([]sql.NullString, len(cols))
			ptr := make([]any, len(cols))
			for i := range vals {
				ptr[i] = &vals[i]
			}
			if err := rows.Scan(ptr...); err != nil {
				rows.Close()
				return nil, err
			}
			var sb []string
			for i, c := range cols {
				v := "NULL"
				if vals[i].Valid {
					v = vals[i].String
				}
				if isClock(v) {
					v = "now"
				}
				sb = append(sb, c[:strings.IndexByte(c, 0)]+"="+v)
			}
			out[t] = append(out[t], strings.Join(sb, " "))
		}
		rows.Close()
		sort.Strings(out[t])
	}
	return out, nil
}

// isClock reports a column holding the present time in seconds or milliseconds.
func isClock(v string) bool {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return false
	}
	now := time.Now().Unix()
	const day = 86400
	return n > now-2*day && n < now+400*day || n > (now-2*day)*1000 && n < (now+400*day)*1000
}

func shareColumns(a, b *DB) {
	for t, cols := range a.cols {
		other := map[string]bool{}
		for _, c := range b.cols[t] {
			other[c] = true
		}
		var both []string
		for _, c := range cols {
			if other[c] {
				both = append(both, c)
			}
		}
		if len(both) == 0 {
			delete(a.cols, t)
			delete(b.cols, t)
			continue
		}
		a.cols[t], b.cols[t] = both, both
	}
}
