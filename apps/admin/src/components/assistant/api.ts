import { apiGet, apiPost } from '../../api/client';
export type Surface = 'onboarding' | 'app' | 'flow_studio';
export type Capabilities = { role: string; tools: { name: string; description: string; mode: 'read' | 'write'; risk: 'low' | 'high' }[] };
export type Attachment = { name: string; mime: string; bytes: number };
export type Message = { id: string; role: 'user' | 'assistant'; content: string; attachments: Attachment[]; actions?: { label: string; href: string }[]; proposal_id?: string | null; created_at: string };
export type CataloguePayload = { currency: string; categories: { key: string; name: string }[]; products: { key: string; category_key: string; name: string; description: string; variants: { name: string; price_minor: number; currency: string }[]; confidence: 'high' | 'low'; note: string; photo_ref?: string }[]; inventory?: { store_id: string; product_key: string; variant_name: string; on_hand: number }[] };
export type InventoryAdjustPayload = { adjustments: { store_id: string; store_name: string; variant_id: string; product_name: string; variant_name: string; current_on_hand: number; new_on_hand: number; reason: string }[] };
export type ProductUpdatePayload = { changes: { product_id: string; variant_id?: string; product_name: string; field: 'name' | 'description' | 'status' | 'price_minor'; from: string | number; to: string | number }[] };
export type StoreHoursPayload = { store_id: string; store_name: string; hours: { day_of_week: number; opens_at: string; closes_at: string; closed: boolean }[] };
type ProposalBase = { id: string; status: 'pending' | 'applied' | 'rejected' | 'expired'; summary: string; permission: string; result: Record<string, unknown> | null; created_at: string; expires_at: string };
export type CatalogueProposal = ProposalBase & { kind: 'catalogue_import'; payload: CataloguePayload };
export type InventoryAdjustProposal = ProposalBase & { kind: 'inventory_adjust'; payload: InventoryAdjustPayload };
export type ProductUpdateProposal = ProposalBase & { kind: 'product_update'; payload: ProductUpdatePayload };
export type StoreHoursProposal = ProposalBase & { kind: 'store_hours_update'; payload: StoreHoursPayload };
export type ExperienceStep = { key: string; type: string; title: string; summary: string; optional?: boolean; required?: boolean; locked?: boolean };
export type ExperienceValidation = { valid: boolean; errors: { step_key?: string; message: string }[]; warnings: { step_key?: string; message: string }[] };
export type ExperienceDraftPayload = { mode: 'automated_commerce' | 'guided_questions' | 'whatsapp_flow' | 'ai'; name: string; purpose: string; entry_keyword: string; connection_id?: string; template_id?: string; graph: unknown; steps: ExperienceStep[]; validation: ExperienceValidation };
export type ExperienceEditPayload = { journey_id: string; version_id: string; base_updated_at: string; graph: unknown; steps: ExperienceStep[]; changes: string[]; validation: ExperienceValidation };
export type ExperienceDraftProposal = ProposalBase & { kind: 'experience_draft'; payload: ExperienceDraftPayload };
export type ExperienceEditProposal = ProposalBase & { kind: 'experience_edit'; payload: ExperienceEditPayload };
export type Proposal = ExperienceDraftProposal | ExperienceEditProposal | CatalogueProposal | InventoryAdjustProposal | ProductUpdateProposal | StoreHoursProposal;
export type ProposalPayload = Proposal['payload'];
export type Session = { id: string; surface: Surface; page?: string; created_at: string };
// The shared client uses the API's standard { data } envelope.
export const assistantApi = {
  capabilities: async () => (await apiGet<Capabilities>('/assistant/capabilities')).data,
  createSession: async (surface: Surface, page?: string) => (await apiPost<Session>('/assistant/sessions', { surface, page })).data,
  messages: async (id: string) => (await apiGet<Message[]>(`/assistant/sessions/${encodeURIComponent(id)}/messages`)).data,
  send: async (id: string, text: string, attachments?: { name: string; data: string }[], page?: string) => (await apiPost<{ messages: Message[]; proposal?: Proposal }>(`/assistant/sessions/${encodeURIComponent(id)}/messages`, { text, attachments, page })).data,
  proposal: async (id: string) => (await apiGet<Proposal>(`/assistant/proposals/${encodeURIComponent(id)}`)).data,
  applyProposal: async (id: string, payload?: ProposalPayload) => (await apiPost<{ proposal: Proposal; result: Record<string, unknown> }>(`/assistant/proposals/${encodeURIComponent(id)}/apply`, { payload })).data,
  rejectProposal: async (id: string) => (await apiPost<Proposal>(`/assistant/proposals/${encodeURIComponent(id)}/reject`, {})).data,
  usage: async () => (await apiGet<{ month_cost_usd: number; limit_usd: number }>('/assistant/usage')).data,
};
