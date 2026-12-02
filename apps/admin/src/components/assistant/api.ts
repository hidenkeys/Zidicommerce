import { apiGet, apiPost } from '../../api/client';
export type Surface = 'onboarding' | 'app' | 'flow_studio';
export type Capabilities = { role: string; tools: { name: string; description: string; mode: 'read' | 'write'; risk: 'low' | 'high' }[] };
export type Attachment = { name: string; mime: string; bytes: number };
export type Message = { id: string; role: 'user' | 'assistant'; content: string; attachments: Attachment[]; proposal_id?: string | null; created_at: string };
export type CataloguePayload = { currency: string; categories: { key: string; name: string }[]; products: { key: string; category_key: string; name: string; description: string; variants: { name: string; price_minor: number; currency: string }[]; confidence: 'high' | 'low'; note: string; photo_ref?: string }[]; inventory?: { store_id: string; product_key: string; variant_name: string; on_hand: number }[] };
export type Proposal = { id: string; kind: 'catalogue_import'; status: 'pending' | 'applied' | 'rejected' | 'expired'; summary: string; permission: string; payload: CataloguePayload; result: Record<string, unknown> | null; created_at: string; expires_at: string };
export type Session = { id: string; surface: Surface; page?: string; created_at: string };
// The shared client uses the API's standard { data } envelope.
export const assistantApi = {
  capabilities: async () => (await apiGet<Capabilities>('/assistant/capabilities')).data,
  createSession: async (surface: Surface, page?: string) => (await apiPost<Session>('/assistant/sessions', { surface, page })).data,
  messages: async (id: string) => (await apiGet<Message[]>(`/assistant/sessions/${encodeURIComponent(id)}/messages`)).data,
  send: async (id: string, text: string, attachments?: { name: string; data: string }[]) => (await apiPost<{ messages: Message[]; proposal?: Proposal }>(`/assistant/sessions/${encodeURIComponent(id)}/messages`, { text, attachments })).data,
  proposal: async (id: string) => (await apiGet<Proposal>(`/assistant/proposals/${encodeURIComponent(id)}`)).data,
  applyProposal: async (id: string, payload?: CataloguePayload) => (await apiPost<{ proposal: Proposal; result: Record<string, unknown> }>(`/assistant/proposals/${encodeURIComponent(id)}/apply`, { payload })).data,
  rejectProposal: async (id: string) => (await apiPost<Proposal>(`/assistant/proposals/${encodeURIComponent(id)}/reject`, {})).data,
  usage: async () => (await apiGet<{ month_cost_usd: number; limit_usd: number }>('/assistant/usage')).data,
};
