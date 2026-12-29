-- Added to a fresh Java server database (whose account 1 is "admin", password
-- "parity-test", with character 1, "Admin") before the script in parity_test.go runs.
INSERT INTO accounts (id, name, password, gender, tos, tempban) VALUES
  (20, 'evan', 'pw', 0, 1, '2005-05-11 00:00:00'),
  (21, 'spouse', 'pw', 1, 1, '2005-05-11 00:00:00');
-- an Evan with something in every list of the character data
INSERT INTO characters (id, accountid, world, name, level, job, exp, gachaexp, str, dex, `int`, luk, hp, maxhp, mp, maxmp,
    ap, sp, fame, map, spawnpoint, skincolor, gender, hair, face, meso, buddyCapacity, partnerId, marriageItemId,
    monsterbookcover, mountlevel, mountexp, mounttiredness, setupslots) VALUES
  (200, 20, 0, 'Evan', 120, 2211, 123456, 7, 40, 41, 42, 43, 31000, 1000, 1100, 1050,
    3, '1,0,300,0,0,0,0,0,0,2', -5, 130020000, 1, 4, 0, 31000, 21000, 987654321, 25, 210, 1112803,
    2380000, 3, 44, 5, 48),
  (201, 20, 0, 'Linked', 77, 100, 0, 0, 4, 4, 4, 4, 50, 50, 5, 5,
    0, '0,0,0,0,0,0,0,0,0,0', 0, 100000000, 0, 0, 0, 30000, 20000, 0, 25, 0, 0, 0, 1, 0, 0, 24);
-- a plain Cygnus knight, whose spawn point the map does not have
INSERT INTO characters (id, accountid, world, name, level, job, sp, map, spawnpoint, gender, hair, face, partnerId, marriageItemId) VALUES
  (210, 21, 0, 'Spouse', 30, 1100, '61,0,0,0,0,0,0,0,0,0', 130020000, 99, 1, 31000, 21000, 200, 1112803);
UPDATE characters SET map = 200082200, spawnpoint = 1 WHERE id = 1;
INSERT INTO marriages (marriageid, husbandid, wifeid) VALUES (5, 200, 210);
INSERT INTO rings (id, partnerRingId, partnerChrId, itemid, partnername) VALUES
  (10, 11, 210, 1112803, 'Spouse'), (11, 10, 200, 1112803, 'Evan'),
  (12, 13, 210, 1112001, 'Spouse'), (14, 15, 1, 1112800, 'Admin'), (16, 17, 1, 1112801, 'Admin');
INSERT INTO pets (petid, name, level, closeness, fullness, summoned, flag) VALUES (30, 'Snowy', 12, 31000, 90, 1, 1), (31, 'Home', 1, 0, 100, 0, 0);
INSERT INTO petignores (petid, itemid) VALUES (30, 2000000), (30, 4000000), (31, 4000001);
INSERT INTO inventoryitems (inventoryitemid, type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration, giftFrom) VALUES
  (1000, 1, 200, 1002357, -1, -101, 1, '', -1, 0, -1, ''),
  (1001, 1, 200, 1040002, -1, -5, 1, 'Smith', -1, 1, -1, ''),
  (1002, 1, 200, 1302000, -1, -11, 1, '', -1, 0, -1, ''),
  (1003, 1, 200, 1702099, -1, -111, 1, '', -1, 0, 1900000000000, ''),
  (1004, 1, 200, 1112803, -1, -12, 1, '', -1, 0, -1, ''),
  (1005, 1, 200, 1112001, -1, -112, 1, '', -1, 0, -1, ''),
  (1006, 1, 200, 1112800, -1, -113, 1, '', -1, 0, -1, ''),
  (1007, 1, 200, 1402001, -1, -13, 1, '', -1, 0, -1, ''),
  (1010, 1, 200, 1112801, 1, 1, 1, '', -1, 0, -1, ''),
  (1011, 1, 200, 1382009, 1, 3, 1, '', -1, 8, -1, ''),
  (1012, 1, 200, 2000000, 2, 1, 5, '', -1, 0, -1, ''),
  (1013, 1, 200, 2070000, 2, 2, 500, 'Me', -1, 0, -1, ''),
  (1014, 1, 200, 3010000, 3, 1, 1, '', -1, 0, -1, ''),
  (1015, 1, 200, 4000000, 4, 24, 100, '', -1, 0, -1, ''),
  (1016, 1, 200, 5000000, 5, 1, 1, '', 30, 0, 1900000000000, ''),
  (1017, 1, 200, 5000001, 5, 2, 1, '', 31, 0, -1, ''),
  (1018, 1, 200, 5120000, 5, 3, 7, '', -1, 0, -1, ''),
  (1020, 1, 210, 1112803, -1, -12, 1, '', -1, 0, -1, '');
INSERT INTO inventoryequipment (inventoryitemid, upgradeslots, level, str, dex, `int`, luk, hp, mp, watk, matk, wdef, mdef, acc, avoid,
    hands, speed, jump, vicious, itemlevel, itemexp, ringid) VALUES
  (1000, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1),
  (1001, 7, 1, 1, 2, 3, 4, 100, 60, 7, 8, 9, 10, 11, 12, 13, 14, 15, 2, 1, 0, -1),
  (1002, 7, 0, 0, 0, 0, 0, 0, 0, 17, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1),
  (1003, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1),
  (1004, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 10),
  (1005, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 12),
  (1006, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 14),
  (1007, 7, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1),
  (1010, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 16),
  (1011, 7, 0, 0, 0, 0, 0, 0, 0, 0, 99, 0, 0, 0, 0, 0, 0, 0, 0, 3, 123, -1),
  (1020, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 11);
-- 1121000 has a master level, and the client is not told about 21110007; 9999999 is no skill
INSERT INTO skills (skillid, characterid, skilllevel, masterlevel, expiration) VALUES
  (1001004, 200, 5, 0, -1), (1121000, 200, 1, 10, 1900000000000), (21110007, 200, 2, 10, -1), (9999999, 200, 1, 1, -1),
  (11000000, 210, 3, 0, -1);
INSERT INTO skillmacros (characterid, position, skill1, skill2, skill3, name, shout) VALUES
  (200, 0, 1001004, 0, 0, 'one', 1), (200, 3, 1, 2, 3, 'four', 0);
INSERT INTO cooldowns (charid, SkillID, length, StartTime) VALUES (200, 1121000, 4000000000000, 1), (200, 1001004, 1000, 1);
INSERT INTO keymap (characterid, `key`, type, action) VALUES
  (200, 2, 4, 10), (200, 89, 5, 53), (200, 91, 7, 2000000), (200, 92, 7, 2000003);
INSERT INTO quickslotkeymapped (accountid, keymap) VALUES (20, 0x0102030405060780);
INSERT INTO trocklocations (characterid, mapid, vip) VALUES (200, 100000000, 0), (200, 101000000, 1), (200, 102000000, 0);
INSERT INTO area_info (charid, area, info) VALUES (200, 21, 'mo1=o'), (200, 5, 'x');
INSERT INTO monsterbook (charid, cardid, level) VALUES (200, 2388001, 5), (200, 2380000, 2);
INSERT INTO newyear (id, senderid, sendername, receiverid, receivername, message, senderdiscard, received, timesent, timereceived) VALUES
  (3, 210, 'Spouse', 200, 'Evan', 'Happy new year', 0, 1, 1700000000000, 1700000001000), (4, 200, 'Evan', 210, 'Spouse', 'And you', 1, 1, 1700000000000, 0);
-- (a card with timereceived 0 that its sender did not discard crashes the Java server when it starts)
-- 3250 keeps its progress under quest 7067 (its infoNumber)
INSERT INTO queststatus (queststatusid, characterid, quest, status, time, expires, forfeited, completed) VALUES
  (50, 200, 1000, 2, 1700000000, 0, 0, 1), (51, 200, 1021, 1, 1700000000, 0, 0, 0), (52, 200, 3250, 1, 1700000000, 0, 0, 0),
  (53, 200, 7067, 0, 1700000000, 0, 0, 0), (54, 200, 2000, 0, 1700000000, 0, 0, 0);
INSERT INTO questprogress (characterid, queststatusid, progressid, progress) VALUES
  (200, 51, 100100, '003'), (200, 51, 100101, '010'), (200, 53, 0, 'info');
INSERT INTO buddies (characterid, buddyid, pending, `group`) VALUES
  (200, 210, 0, 'Default Group'), (200, 201, 0, 'A group name of 1'), (200, 1, 1, NULL), (210, 200, 0, 'Default Group');
INSERT INTO notes (id, `to`, `from`, message, timestamp, fame, deleted) VALUES
  (60, 'Evan', 'Spouse', 'Hello', 1700000000000, 1, 0), (61, 'Evan', 'Spouse', 'Gone', 1700000000000, 0, 1), (62, 'Evan', 'Admin', 'Hi', 1700000000001, 0, 0);
INSERT INTO dueypackages (ReceiverId, SenderName, Checked, Type) VALUES (200, 'Spouse', 1, 0), (200, 'Spouse', 1, 1);
