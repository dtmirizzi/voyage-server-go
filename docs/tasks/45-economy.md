# Task 45 — economy: cash shop, MTS, player interaction, coupons, merchants

**You own:** `server/channel/economy.go` (new) + ONE dispatch hunk. Port:
- PLAYER_INTERACTION (987 lines — player shops, trades, mini-game rooms:
  port the state machine for personal shops + trade at Java fidelity;
  omok/matchcard rooms can be skeleton state machines)
- ENTER_CASHSHOP (97) + CASH_OPERATION: the cash shop entry + buy/gift
  core (nxCredit/nxPrepaid columns, gifts table)
- ENTER_MTS (126) + MTS_OPERATION (985 — the auction house; port the
  browse/buy/sell/list core against the mts tables)
- COUPON_CODE (281): code redemption
- HIRED_MERCHANT_REQUEST (91) + the merchant DB paths (fredstorage)
Java refs: the handlers + server/MTS*, server/PlayerInteraction*,
CashShop.java, the SQL tables 013/014/019/024/025. Port each system's core
loop with DB parity; exotic branches can follow. Tests per system with fake
sessions + throwaway DB rows. Update the coverage count.
