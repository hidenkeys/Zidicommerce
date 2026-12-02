CREATE TABLE assistant_sessions (
 id UUID PRIMARY KEY,
 organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
 user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 surface TEXT NOT NULL CHECK (surface IN ('onboarding','app','flow_studio')),
 page TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE (organization_id, id)
);
CREATE TABLE assistant_proposals (
 id UUID PRIMARY KEY,
 organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
 session_id UUID NOT NULL,
 kind TEXT NOT NULL CHECK (kind = 'catalogue_import'),
 status TEXT NOT NULL CHECK (status IN ('pending','applied','rejected','expired')),
 summary TEXT NOT NULL,
 payload JSONB NOT NULL,
 permission TEXT NOT NULL,
 created_by UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at TIMESTAMPTZ NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 applied_at TIMESTAMPTZ,
 applied_by UUID REFERENCES users(id) ON DELETE SET NULL,
 result JSONB NOT NULL DEFAULT 'null',
 UNIQUE (organization_id, id),
 FOREIGN KEY (organization_id,session_id) REFERENCES assistant_sessions(organization_id,id) ON DELETE CASCADE
);
CREATE TABLE assistant_messages (
 id UUID PRIMARY KEY,
 session_id UUID NOT NULL,
 organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
 role TEXT NOT NULL CHECK (role IN ('user','assistant')),
 content TEXT NOT NULL,
 attachments JSONB NOT NULL DEFAULT '[]',
 proposal_id UUID,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 FOREIGN KEY (organization_id,session_id) REFERENCES assistant_sessions(organization_id,id) ON DELETE CASCADE,
 FOREIGN KEY (organization_id,proposal_id) REFERENCES assistant_proposals(organization_id,id) ON DELETE CASCADE
);
CREATE TABLE assistant_ai_usage (
 id UUID PRIMARY KEY,
 organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
 user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 feature TEXT NOT NULL,
 model TEXT NOT NULL,
 input_tokens INTEGER NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
 output_tokens INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
 cost_usd NUMERIC(14,6) NOT NULL DEFAULT 0 CHECK (cost_usd >= 0),
 status TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX assistant_sessions_owner_idx ON assistant_sessions(organization_id,user_id,created_at);
CREATE INDEX assistant_messages_history_idx ON assistant_messages(organization_id,session_id,created_at);
CREATE INDEX assistant_proposals_pending_idx ON assistant_proposals(organization_id,status,expires_at);
CREATE INDEX assistant_ai_usage_budget_idx ON assistant_ai_usage(organization_id,created_at);
