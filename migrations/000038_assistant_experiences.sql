-- Experience proposals reuse the existing review/apply lifecycle and storage.
ALTER TABLE assistant_proposals DROP CONSTRAINT assistant_proposals_kind_check;
ALTER TABLE assistant_proposals ADD CONSTRAINT assistant_proposals_kind_check
 CHECK (kind IN ('catalogue_import','inventory_adjust','product_update','store_hours_update','experience_draft','experience_edit'));
