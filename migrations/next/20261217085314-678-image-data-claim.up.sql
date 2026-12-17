-- #678: the data claim on an image. While an upload (saving) or a web-download import
-- (importing) writes an image's data, reserved_by holds the node name and reserved_owner the
-- process (reservation_owners.owner_id) that claimed it, as volumes and snapshots record their
-- create reservations. The node's sweep sets an image whose claiming process stopped to killed;
-- the finalise, the undo and the sweep clear both.
ALTER TABLE images ADD COLUMN reserved_by TEXT;
ALTER TABLE images ADD COLUMN reserved_owner TEXT;
