DROP TABLE IF EXISTS webhook_events;
ALTER TABLE idempotency_keys DROP COLUMN IF EXISTS funding_intent_id;
DROP TABLE IF EXISTS funding_intents;
