-- The few rows that database tests expect of a server that has been played on. All made up,
-- except the ids that the tests ask for.
INSERT INTO accounts (name, password, gender, tos, birthday) VALUES ('admin', 'x', 0, 1, '2005-05-11');
INSERT INTO characters (accountid, world, name, map, gm) VALUES (LAST_INSERT_ID(), 0, 'Admin', 100000000, 6);
INSERT INTO drop_data (dropperid, itemid, minimum_quantity, maximum_quantity, questid, chance)
VALUES (100100, 4000019, 1, 1, 0, 600000);
INSERT INTO drop_data_global (continent, itemid, minimum_quantity, maximum_quantity, questid, chance)
VALUES (-1, 2000000, 1, 1, 0, 1000);
INSERT INTO shops (shopid, npcid) VALUES (1, 9000000);
INSERT INTO shopitems (shopid, itemid, price, pitch, position) VALUES (1, 2000000, 50, 0, 1);
INSERT INTO reactordrops (reactorid, itemid, chance, questid) VALUES (2001, 2000000, 1, -1);
