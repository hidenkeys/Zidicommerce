import { useEffect, useState, type ReactNode } from 'react';
import { Badge, Button, ErrorState, Field, Input, Modal, Select, Textarea } from '../ui';
import { CatalogueDraftReview } from './CatalogueDraftReview';
import { assistantApi, type Proposal, type ProposalPayload, type InventoryAdjustProposal, type ProductUpdateProposal, type StoreHoursProposal } from './api';
import './proposal-review.css';
import { humanStatus } from '../../lib/format';
import type { MemberInviteProposal, MemberUpdateProposal, MemberRemoveProposal, KnowledgeAddProposal } from './api';
import { ExperienceDraftReview, ExperienceEditReview } from './ExperienceReview';
import type { ExperienceStep } from './api';

type ReviewProps<T extends Proposal = Proposal> = { proposal: T; canWrite?: boolean; canApply?: boolean; onApplied?: (result: Record<string, unknown>) => void; onRefine?: (prompt?: string) => void; beforeSteps?: ExperienceStep[] };
function useReview<T extends Proposal>({ proposal, canWrite = true, canApply = true, onApplied }: ReviewProps<T>) {
  const [current, setCurrent] = useState<Proposal>(proposal);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState(false);
  const [clock, setClock] = useState(Date.now());
  useEffect(() => { const timer = window.setInterval(() => setClock(Date.now()), 1000); return () => window.clearInterval(timer); }, []);
  const expired = current.status === 'expired' || (current.status === 'pending' && new Date(current.expires_at).getTime() <= clock);
  const disabled = busy || !canWrite || current.status !== 'pending' || expired || conflict;
  async function apply(payload: ProposalPayload, valid: boolean) {
    if (disabled || !canApply || !valid) return;
    setBusy(true); setError('');
    try { const response = await assistantApi.applyProposal(current.id, payload); setCurrent({ ...response.proposal, result: response.result }); setConfirm(false); onApplied?.(response.result); }
    catch (cause) { const stale = (cause as { status?: number }).status === 409; setConflict(stale); setError(stale && !['member_invite', 'member_update', 'member_remove', 'knowledge_add'].includes(current.kind) ? 'Values changed since this draft was created. Ask Zidi for a fresh draft.' : cause instanceof Error ? cause.message : 'Could not apply this draft. Please try again.'); setConfirm(false); }
    finally { setBusy(false); }
  }
  async function discard() {
    if (busy || !canWrite || current.status !== 'pending' || expired) return;
    setBusy(true); setError('');
    try { setCurrent(await assistantApi.rejectProposal(current.id)); }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'Could not discard this draft. Please try again.'); }
    finally { setBusy(false); }
  }
  return { current, confirm, setConfirm, busy, error, expired, disabled, canApply, canWrite, apply, discard };
}
function ReviewFrame({ title, state, payload, valid, children }: { title: string; state: ReturnType<typeof useReview>; payload: ProposalPayload; valid: boolean; children: ReactNode }) {
  const s = state;
  return <section className="zidi-draft zidi-proposal-review" aria-label={`${title} draft review`}>
    <header><h3>Review {title.toLowerCase()}</h3><p>{s.current.summary}</p></header>
    {s.current.status === 'applied' ? <p className="zidi-assistant-notice" role="status">Changes applied.</p> : s.current.status === 'rejected' ? <p role="status">Draft discarded. Nothing was changed.</p> : s.expired ? <p role="status">This draft has expired. Ask Zidi for a fresh draft.</p> : <p className="zidi-assistant-muted">Nothing changes until you confirm.</p>}
    <fieldset className="zidi-draft-fields" disabled={s.disabled}>{children}</fieldset>
    {s.error && <ErrorState title="Draft could not be updated" body={s.error} />}
    {!s.canApply && s.current.status === 'pending' && <p className="zidi-assistant-notice" role="note">Your role cannot apply these changes. Ask an administrator to review this draft.</p>}
    {!valid && s.current.status === 'pending' && <p className="zidi-assistant-muted">Check all values before applying this draft.</p>}
    {s.current.status === 'pending' && !s.expired && <div className="zidi-draft-actions"><Button variant="primary" disabled={s.disabled || !s.canApply || !valid} onClick={() => s.setConfirm(true)}>Apply changes</Button><Button disabled={s.busy || !s.canWrite || s.current.status !== 'pending' || s.expired} loading={s.busy} onClick={() => void s.discard()}>Discard</Button></div>}
    <Modal open={s.confirm} title={`Apply ${title.toLowerCase()}?`} description="Confirm the changes shown in this draft." onClose={() => !s.busy && s.setConfirm(false)} footer={<><Button disabled={s.busy} onClick={() => s.setConfirm(false)}>Cancel</Button><Button variant="primary" disabled={s.disabled || !s.canApply || !valid} loading={s.busy} onClick={() => void s.apply(payload, valid)}>Confirm apply</Button></>} />
  </section>;
}
export function InventoryAdjustReview(props: ReviewProps<InventoryAdjustProposal>) {
  const state = useReview(props);
  const [payload, setPayload] = useState(() => structuredClone(props.proposal.payload));
  const valid = payload.adjustments.length > 0 && payload.adjustments.every(row => Number.isSafeInteger(row.new_on_hand) && row.new_on_hand >= 0 && row.reason.trim());
  const children = <div className="zidi-proposal-table"><table><thead><tr><th>Store</th><th>Product / variant</th><th>Current → new</th><th>Reason</th><th><span className="sr-only">Actions</span></th></tr></thead><tbody>{payload.adjustments.map((row, index) => <tr key={`${row.store_id}-${row.variant_id}-${index}`}><td>{row.store_name}</td><td>{row.product_name}<small>{row.variant_name}</small></td><td><span>{row.current_on_hand} → </span><Input aria-label={`New stock for ${row.product_name} at ${row.store_name}`} type="number" min="0" step="1" value={Number.isFinite(row.new_on_hand) ? row.new_on_hand : ''} onChange={event => setPayload(previous => ({ adjustments: previous.adjustments.map((entry, i) => i === index ? { ...entry, new_on_hand: event.target.value === '' ? NaN : Number(event.target.value) } : entry) }))} /><Badge tone={row.new_on_hand < row.current_on_hand ? 'warning' : 'success'}>{row.new_on_hand - row.current_on_hand >= 0 ? '+' : ''}{row.new_on_hand - row.current_on_hand}</Badge></td><td><Input aria-label={`Reason for ${row.product_name} at ${row.store_name}`} value={row.reason} onChange={event => setPayload(previous => ({ adjustments: previous.adjustments.map((entry, i) => i === index ? { ...entry, reason: event.target.value } : entry) }))} /></td><td><Button size="sm" variant="ghost" onClick={() => setPayload(previous => ({ adjustments: previous.adjustments.filter((_, i) => i !== index) }))}>Remove row</Button></td></tr>)}</tbody></table></div>;
  return ReviewFrame({ title: 'Inventory adjustment', state, payload, valid, children });
}
const fieldLabels = { name: 'Name', description: 'Description', status: 'Status', price_minor: 'Price' };
export function formatProposalPrice(value: string | number) { return new Intl.NumberFormat('en-NG', { style: 'currency', currency: 'NGN' }).format(Number(value) / 100); }
export function ProductUpdateReview(props: ReviewProps<ProductUpdateProposal>) {
  const state = useReview(props);
  const [payload, setPayload] = useState(() => structuredClone(props.proposal.payload));
  const valid = payload.changes.length > 0 && payload.changes.every(change => change.field === 'price_minor' ? Number.isSafeInteger(change.to) && Number(change.to) >= 0 : change.field === 'status' ? ['active', 'inactive'].includes(String(change.to)) : change.field === 'description' || String(change.to).trim());
  const children = payload.changes.map((change, index) => {
    const edit = (value: string) => setPayload(previous => ({ changes: previous.changes.map((entry, i) => i === index ? { ...entry, to: entry.field === 'price_minor' ? value === '' ? NaN : Math.round(Number(value) * 100) : value } : entry) }));
    return <div className="zidi-proposal-change" key={`${change.product_id}-${change.field}-${index}`}><strong>{change.product_name}</strong><p>{fieldLabels[change.field]}: <span className="zidi-assistant-muted">{change.field === 'price_minor' ? formatProposalPrice(change.from) : String(change.from) || '(empty)'}</span> → <strong>{change.field === 'price_minor' ? formatProposalPrice(change.to) : String(change.to) || '(empty)'}</strong></p><Field label={change.field === 'price_minor' ? 'New price (NGN)' : `New ${fieldLabels[change.field].toLowerCase()}`}>{change.field === 'description' ? <Textarea value={String(change.to)} onChange={event => edit(event.target.value)} /> : change.field === 'status' ? <Select value={String(change.to)} onChange={event => edit(event.target.value)}>{['active', 'inactive'].map(status => <option key={status} value={status}>{status}</option>)}</Select> : <Input type={change.field === 'price_minor' ? 'number' : 'text'} min={change.field === 'price_minor' ? '0' : undefined} step={change.field === 'price_minor' ? '0.01' : undefined} value={change.field === 'price_minor' ? Number.isFinite(Number(change.to)) ? Number(change.to) / 100 : '' : String(change.to)} onChange={event => edit(event.target.value)} />}</Field></div>;
  });
  return ReviewFrame({ title: 'Product update', state, payload, valid: !!valid, children });
}
const days = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
export function StoreHoursReview(props: ReviewProps<StoreHoursProposal>) {
  const state = useReview(props);
  const [payload, setPayload] = useState(() => ({ ...structuredClone(props.proposal.payload), hours: days.map((_, day) => structuredClone(props.proposal.payload.hours.find(row => row.day_of_week === day) ?? { day_of_week: day, opens_at: '09:00', closes_at: '17:00', closed: true })) }));
  const valid = payload.hours.every(row => row.closed || (/^([01]\d|2[0-3]):[0-5]\d$/.test(row.opens_at) && /^([01]\d|2[0-3]):[0-5]\d$/.test(row.closes_at) && row.opens_at !== row.closes_at));
  const children = <><h4>{payload.store_name}</h4><div className="zidi-hours-grid">{payload.hours.map((row, index) => {
    const edit = (update: Partial<typeof row>) => setPayload(previous => ({ ...previous, hours: previous.hours.map((entry, i) => i === index ? { ...entry, ...update } : entry) }));
    return <div className="zidi-hours-day" key={row.day_of_week}><strong>{days[row.day_of_week]}</strong><label><input type="checkbox" checked={row.closed} onChange={event => edit({ closed: event.target.checked })} />Closed</label><Field label={`${days[row.day_of_week]} opens`}><Input type="time" disabled={state.disabled || row.closed} value={row.opens_at} onChange={event => edit({ opens_at: event.target.value })} /></Field><Field label={`${days[row.day_of_week]} closes`}><Input type="time" disabled={state.disabled || row.closed} value={row.closes_at} onChange={event => edit({ closes_at: event.target.value })} /></Field></div>;
  })}</div></>;
  return ReviewFrame({ title: 'Store hours', state, payload, valid, children });
}
export function MemberReview(props: ReviewProps<MemberInviteProposal | MemberUpdateProposal | MemberRemoveProposal>) {
  const state = useReview(props);
  const { proposal } = props;
  const payload = proposal.payload;
  let children: ReactNode;
  if (proposal.kind === 'member_invite') {
    const invite = proposal.payload;
    children = <><h4>{invite.first_name} {invite.last_name}</h4><p>{invite.email}</p><p>Role: <strong>{humanStatus(invite.role)}</strong></p><p>Stores: {invite.stores?.length ? invite.stores.join(', ') : 'No store assignments'}</p>{state.current.status === 'pending' && <p className="zidi-assistant-muted">Applying this draft sends an invitation email.</p>}</>;
  } else {
    const member = proposal.payload;
    children = <><h4>{member.member_name}</h4><p>{member.email}</p>{proposal.kind === 'member_remove' ? <p>Remove this member’s workspace access.</p> : <>{member.role && <p>Role: {humanStatus(member.current_role)} → <strong>{humanStatus(member.role)}</strong></p>}{member.status && <p>Access: {humanStatus(member.current_status)} → <strong>{humanStatus(member.status)}</strong></p>}</>}</>;
  }
  return ReviewFrame({ title: proposal.kind === 'member_invite' ? 'Team invitation' : proposal.kind === 'member_remove' ? 'Member removal' : 'Member update', state, payload, valid: true, children });
}
export function KnowledgeAddReview(props: ReviewProps<KnowledgeAddProposal>) {
  const state = useReview(props);
  const payload = props.proposal.payload;
  const valid = payload.entries.length > 0 && payload.entries.length <= 50 && payload.entries.every(entry => entry.title.trim() && entry.title.length <= 200 && entry.content.trim() && entry.content.length <= 6000);
  const children = <><p>{payload.entries.length} knowledge {payload.entries.length === 1 ? 'entry' : 'entries'} {state.current.status === 'applied' ? (payload.entries.length === 1 ? 'is now active' : 'are now active') : 'will become active'}.</p>{payload.entries.map((entry, index) => <article className="zidi-proposal-change" key={index}><h4>{entry.title}</h4><Badge tone="info">{humanStatus(entry.kind)}</Badge><p style={{ whiteSpace: 'pre-wrap' }}>{entry.content}</p></article>)}</>;
  return ReviewFrame({ title: 'Business knowledge', state, payload, valid, children });
}
export function ProposalReview(props: ReviewProps) {
  const { proposal } = props;
  switch (proposal.kind) {
    case 'member_invite': case 'member_update': case 'member_remove': return <MemberReview {...props} proposal={proposal} />;
    case 'knowledge_add': return <KnowledgeAddReview {...props} proposal={proposal} />;
    case 'experience_draft': return <ExperienceDraftReview {...props} proposal={proposal} />;
    case 'experience_edit': return <ExperienceEditReview {...props} proposal={proposal} />;
    case 'catalogue_import': return <CatalogueDraftReview {...props} proposal={proposal} />;
    case 'inventory_adjust': return <InventoryAdjustReview {...props} proposal={proposal} />;
    case 'product_update': return <ProductUpdateReview {...props} proposal={proposal} />;
    case 'store_hours_update': return <StoreHoursReview {...props} proposal={proposal} />;
    default: return <p role="status">This draft type is not supported. Ask Zidi for a fresh draft.</p>;
  }
}
