-- Morning Briefing loses its trigger phrases (decision 2026-12-16-checkin-drafts-and-reminders,
-- 5): "give me my briefing" goes to the model, which reads a known member's check-in brief. Only
-- copies still carrying the seeded phrases change; a household's own phrases stay.
-- +goose Up
UPDATE cc_routines SET trigger_phrases = '[]'
WHERE slug = 'morning_briefing' AND json_valid(trigger_phrases)
  AND json(trigger_phrases) = json('["morning briefing","daily briefing","give me my briefing","what''s happening today","catch me up","daily update"]');

-- +goose Down
UPDATE cc_routines SET trigger_phrases = '["morning briefing","daily briefing","give me my briefing","what''s happening today","catch me up","daily update"]'
WHERE slug = 'morning_briefing' AND trigger_phrases = '[]';
