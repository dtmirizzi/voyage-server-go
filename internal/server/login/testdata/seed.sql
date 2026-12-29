-- Added to a fresh Java server database (whose account 1 is "admin", password
-- "parity-test", with character 1, "Admin") before the scripts in parity_test.go run.
INSERT INTO accounts (id, name, password, gender, tos, banned, greason, tempban) VALUES
  (10, 'banned',   'pw', 0, 1, 1, 2, '2005-05-11 00:00:00'),
  (11, 'tempban',  'pw', 0, 1, 0, 5, '2035-01-02 03:04:05'),
  (12, 'oldplain', 'pw', 0, 0, 0, 0, '2005-05-11 00:00:00'),
  (13, 'oldsha1',  SHA1('pw'), 1, 1, 0, 0, '2005-05-11 00:00:00');
UPDATE accounts SET characterslots = 6 WHERE id = 1;
-- an Evan (SP per skill book) in a family, with HP over what the client is told, and
-- cash items over normal ones, alone, and as a weapon
INSERT INTO characters (id, accountid, world, name, level, job, exp, gachaexp, str, dex, `int`, luk, hp, maxhp, mp, maxmp,
    ap, sp, fame, map, spawnpoint, skincolor, gender, hair, face, familyId, `rank`, rankMove, jobRank, jobRankMove)
  VALUES (50, 1, 0, 'Evan', 200, 2211, 123456, 7, 40, 41, 42, 43, 31000, 32000, 31001, 32001,
    3, '1,0,300,0,0,0,0,0,0,2', -5, 100000000, 3, 4, 1, 31000, 21000, 9, 12, -3, 4, 5);
-- a plain Warrior
INSERT INTO characters (id, accountid, world, name, level, job, sp, hair, face, `rank`, jobRank)
  VALUES (51, 1, 0, 'TwelveLetter', 30, 100, '61,0,0,0,0,0,0,0,0,0', 30000, 20000, 2, 1);
INSERT INTO inventoryitems (inventoryitemid, type, characterid, itemid, inventorytype, position, quantity, owner, flag, giftFrom) VALUES
  (1000, 1, 50, 1002357, -1, -101, 1, '', 0, ''),
  (1001, 1, 50, 1040002, -1, -5, 1, '', 0, ''),
  (1002, 1, 50, 1042003, -1, -105, 1, '', 0, ''),
  (1003, 1, 50, 1302000, -1, -11, 1, '', 0, ''),
  (1004, 1, 50, 1702099, -1, -111, 1, '', 0, ''),
  (1005, 1, 50, 1042003, -1, -106, 1, '', 0, ''),
  (1006, 1, 50, 1060002, -1, -6, 1, '', 0, ''),
  (1007, 1, 50, 2000000, 2, 1, 5, '', 0, '');
INSERT INTO inventoryequipment (inventoryitemid) VALUES (1000), (1001), (1002), (1003), (1004), (1005), (1006);
