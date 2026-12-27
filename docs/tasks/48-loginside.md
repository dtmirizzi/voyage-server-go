# Task 48 — login-side handlers: view-all-char, transfers, delete, guest

**You own:** `server/login/` handler additions (additive files) — the login
dispatch is in server/login/handlers.go (ADD cases). Port:
VIEW_ALL_CHAR (133), PICK_ALL_CHAR (121), VIEW_ALL_WITH_PIC (101),
VIEW_ALL_PIC_REGISTER (98), DELETE_CHAR (96 — char delete with guild/quest
cleanup per Java), GUEST_LOGIN, NAME_TRANSFER (18), WORLD_TRANSFER,
REMOTE_STORE (remote NPC storage access). Java: the login handlers in
net/server/handlers/login/. Tests per handler with the fake-conn harness
+ throwaway DB rows. Update the coverage count.
Commit as `login: view-all/transfer/delete handlers`.
