-- +goose Up
-- Spotify is no longer a shared sign-in (docs/SETUP-PARITY.md, Spotify option 2): each person signs
-- in with the Spotify add-on's own OAuth on each computer, sealed to it. The tokens jarvisd held
-- are dropped; people sign in again on the add-on's page.
DELETE FROM cc_account_signins WHERE provider = 'spotify';
