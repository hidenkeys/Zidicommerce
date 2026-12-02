ALTER TABLE assistant_messages ADD COLUMN actions JSONB NOT NULL DEFAULT '[]';
ALTER TABLE assistant_messages ADD CONSTRAINT assistant_messages_actions_array CHECK (jsonb_typeof(actions) = 'array');
ALTER TABLE assistant_proposals DROP CONSTRAINT assistant_proposals_kind_check;
ALTER TABLE assistant_proposals ADD CONSTRAINT assistant_proposals_kind_check
 CHECK (kind IN ('catalogue_import','inventory_adjust','product_update','store_hours_update'));
