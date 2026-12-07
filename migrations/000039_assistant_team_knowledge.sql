-- Team management and business knowledge proposals reuse the review/apply lifecycle.
ALTER TABLE assistant_proposals DROP CONSTRAINT assistant_proposals_kind_check;
ALTER TABLE assistant_proposals ADD CONSTRAINT assistant_proposals_kind_check
 CHECK (kind IN ('catalogue_import','inventory_adjust','product_update','store_hours_update','experience_draft','experience_edit','member_invite','member_update','member_remove','knowledge_add'));
