-- +goose Up
-- ChatGPT-style conversation history (loop item 226): a thread message remembers the
-- conversation and node it came from, so GET …/conversations can group them. NULL for messages
-- from before this migration and for Jarvis's inbox cards, which belong to no conversation.
ALTER TABLE cc_thread_messages ADD COLUMN conversation_id TEXT;
ALTER TABLE cc_thread_messages ADD COLUMN node_id TEXT;
CREATE INDEX idx_cc_thread_messages_conversation ON cc_thread_messages (household_id, user_id, conversation_id, id);

-- +goose Down
DROP INDEX idx_cc_thread_messages_conversation;
ALTER TABLE cc_thread_messages DROP COLUMN node_id;
ALTER TABLE cc_thread_messages DROP COLUMN conversation_id;
