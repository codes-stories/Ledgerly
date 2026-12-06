ALTER TABLE card_transactions DROP CONSTRAINT card_transactions_status_check;
ALTER TABLE card_transactions ADD CONSTRAINT card_transactions_status_check
 CHECK (status IN ('authorized','settled','reversed','declined','cancelled'));
ALTER TABLE card_events DROP CONSTRAINT card_events_event_type_check;
ALTER TABLE card_events ADD CONSTRAINT card_events_event_type_check
 CHECK (event_type IN ('authorization','settlement','reversal','cancellation'));

ALTER TABLE payments DROP CONSTRAINT payments_status_check;
ALTER TABLE payments ADD CONSTRAINT payments_status_check
 CHECK (status IN ('pending','completed','failed','returned'));
ALTER TABLE payment_events DROP CONSTRAINT payment_events_event_type_check;
ALTER TABLE payment_events ADD CONSTRAINT payment_events_event_type_check
 CHECK (event_type IN ('completed','failed','returned'));
