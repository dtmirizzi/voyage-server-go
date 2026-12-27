# Task 39 — inventory: items, scrolls, drops, pickup

**You own:** `server/channel/inventory.go`, `server/channel/drops.go` (new
files) + exactly ONE dispatch hunk in session.go (add your cases together;
rebase on conflict, keep both sides). Port from Java:

Handlers (the inventory family): USE_ITEM, USE_RETURN_SCROLL, USE_CASH_ITEM,
USE_UPGRADE_SCROLL (ScrollHandler 208), USE_SKILL_BOOK (109), USE_CATCH_ITEM
(230), USE_MOUNT_FOOD, PET_FOOD, ITEM_MOVE, ITEM_DROP? (check names against
PacketProcessor), ITEM_SORT (InventoryMergeHandler 120), ITEM_SORT2
(InventorySortHandler 344), MESO_DROP, PICKUP (InventoryPickupHandler),
NPC_SHOP (NPCShopHandler: buy/sell/recharge) if not covered.
Java refs: handlers in net/server/channel/handlers/, the engine in
client/inventory/manipulator/InventoryManipulator.java + Inventory.java,
drops: server/maps/MapleMap drop spawn + drop data (Etc drop_data, the
drop_data DB table), PacketCreator dropItemFromMapObject/pickup.

Scope:
1. Inventory ops: move/merge/sort/drop/meso-drop/pickup with the exact
   Java byte shapes (updateInventorySlots, drop packets, pickup results).
2. Item use: potions (stat effects via the stat-update packets),
   return scrolls (warp — reuse the portal warp), scroll upgrades (the
   ScrollHandler success/fail/cursed flow), skill books, pet food.
3. Mob drops: on kill (attack.go's kill path — coordinate by ADDING a
   hook call, do not edit attack.go's logic) spawn drops from the drop
   tables (read the Java drop resolution: DB drop_data + the Etc data),
   drop packets, pickup validation (owner-only window, position check).
4. DB: inventoryitems inserts/updates/deletes on the existing save path.
5. Tests: fixtures per handler family + an e2e: kill a snail → drop
   appears → pick it up → it is in the inventory → save → DB row exists.
Update the coverage gate count in your commit message.
