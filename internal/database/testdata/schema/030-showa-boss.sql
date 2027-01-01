-- db/data/280-showa-boss.sql of the Java server
ALTER TABLE bosslog_daily MODIFY bosstype ENUM ('ZAKUM','HORNTAIL','PINKBEAN','SCARGA','PAPULATUS','SHOWA') NOT NULL;
