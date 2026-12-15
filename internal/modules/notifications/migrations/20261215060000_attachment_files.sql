-- Files jarvisd attaches that aren't images or video (G5 decision 5 and Q8: what an errand
-- downloaded in Jarvis's own browser): name is the file's name, served as a download;
-- expires_at, when set, is when the cleanup sweep drops the attachment (30 days for downloads),
-- before its item goes.

-- +goose Up
ALTER TABLE notifications_inbox_attachments ADD COLUMN name TEXT;
ALTER TABLE notifications_inbox_attachments ADD COLUMN expires_at TEXT;

-- +goose Down
ALTER TABLE notifications_inbox_attachments DROP COLUMN expires_at;
ALTER TABLE notifications_inbox_attachments DROP COLUMN name;
