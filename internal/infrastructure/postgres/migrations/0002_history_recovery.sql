-- Restored envelopes are not part of the original idempotent send.
ALTER TABLE message_keys ADD COLUMN restored boolean NOT NULL DEFAULT false;
