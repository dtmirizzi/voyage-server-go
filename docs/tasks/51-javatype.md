# Task 51 — Java.type host shims: the last 69 corpus scripts

**You own:** `script/bind.go` + `script/javatype.go` (new). The corpus
(parity/script_corpus_report.json) now shows 69 scripts failing on Java.type
host access (was 62 + new classifications). Close them:

1. Read the report's java_type script list; extract every Java.type class
   they use (the known set: LifeFactory, PacketCreator, java.awt.Point,
   PartyCharacter[], GameConstants (done), Job, YamlConfig, InventoryType,
   Item, ExpeditionType, PlayerNPC, BuffStat, WeddingPackets,
   java.awt.Rectangle, Server, Channel, MapId, ShopFactory,
   ItemInformationProvider, Gachapon, ExpTable, InventoryManipulator,
   CommandsExecutor, Character...).
2. For each: a goja shim object with the METHODS those scripts actually
   call (grep the scripts for `<Class>.<method>` pairs — implement exactly
   those, citing the Java class). Map to the landed Go packages where they
   exist (world, character, packet builders...); stub with clear errors
   where the subsystem isn't ported yet.
3. Re-run the corpus after each shim group; the java_type count must fall.
   Target: java_type → 0 (stubs allowed if the script's call sites now
   resolve; runtime errors on un-stubbed methods are logged, not failed).
4. Tests per shim (fixture script calling the shim).
Commit as `script: Java.type shims close the corpus`.
