import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { GitBranch, HelpCircle, MessageSquare, ShoppingBag, Trash2 } from 'lucide-react';
import { Badge, Button, ErrorState, Field, Input, Modal, Textarea } from '../ui';
import { WhatsAppPhone } from '../whatsapp/WhatsAppPhone';
import { WhatsAppThread } from '../whatsapp/WhatsAppThread';
import { experienceModeLabel } from '../../lib/experience-modes';
import { assistantApi, type ExperienceDraftProposal, type ExperienceEditProposal, type ExperienceStep } from './api';
import './experience-review.css';

type ExperienceProposal = ExperienceDraftProposal | ExperienceEditProposal;
export type ExperienceReviewProps<T extends ExperienceProposal> = { proposal: T; canWrite?: boolean; canApply?: boolean; onApplied?: (result: Record<string, unknown>) => void; onRefine?: (prompt?: string) => void; beforeSteps?: ExperienceStep[] };
export function outlineDiff(before: ExperienceStep[], after: ExperienceStep[]) {
  return [...before.filter(step => !after.some(next => next.key === step.key)).map(step => ({ kind: 'Removed', before: step, after: undefined })), ...after.map(step => {
    const original = before.find(previous => previous.key === step.key);
    return { kind: !original ? 'Added' : original.type !== step.type || original.title !== step.title || original.summary !== step.summary ? 'Changed' : 'Unchanged', before: original, after: step };
  })];
}
function StepIcon({ type }: { type: string }) {
  const Icon = /question|address|quantity/.test(type) ? HelpCircle : /condition|branch/.test(type) ? GitBranch : /cart|order|product|payment/.test(type) ? ShoppingBag : MessageSquare;
  return <Icon size={17} aria-hidden="true" />;
}
function ValidationSummary({ validation }: { validation: ExperienceProposal['payload']['validation'] }) {
  return <section className={`experience-validation${!validation.valid || validation.errors.length ? ' has-errors' : ''}`} aria-label="Validation summary" role={validation.errors.length ? 'alert' : 'status'}><strong>{validation.valid && !validation.errors.length ? 'Validation passed' : 'Needs attention before publishing'}</strong>{!validation.valid || validation.errors.length ? <p>You can create or update this draft. Fix validation errors in the editor before publishing.</p> : null}{validation.errors.map((issue, index) => <p key={`error-${index}`}>Error{issue.step_key ? ` · ${issue.step_key}` : ''}: {issue.message}</p>)}{validation.warnings.map((issue, index) => <p key={`warning-${index}`}>Warning{issue.step_key ? ` · ${issue.step_key}` : ''}: {issue.message}</p>)}</section>;
}
function ExperienceReview<T extends ExperienceProposal>({ proposal, canWrite = true, canApply = true, onApplied, onRefine, beforeSteps = [] }: ExperienceReviewProps<T>) {
  const navigate = useNavigate();
  const [payload, setPayload] = useState<ExperienceProposal['payload']>(() => structuredClone(proposal.payload));
  const [status, setStatus] = useState(proposal.status);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [conflict, setConflict] = useState(false);
  const [clock, setClock] = useState(Date.now());
  useEffect(() => { const timer = window.setInterval(() => setClock(Date.now()), 1000); return () => window.clearInterval(timer); }, []);
  const draft = 'mode' in payload ? payload : undefined;
  const edit = 'changes' in payload ? payload : undefined;
  const expired = status === 'expired' || new Date(proposal.expires_at).getTime() <= clock;
  const disabled = busy || !canWrite || status !== 'pending' || expired;
  const applyLabel = draft ? 'Create draft in Flow Studio' : 'Apply to draft';
  async function apply() {
    if (disabled || !canApply || conflict) return;
    setBusy(true); setError('');
    try {
      const response = await assistantApi.applyProposal(proposal.id, payload);
      setStatus(response.proposal.status); setConfirm(false); onApplied?.(response.result);
      const href = response.result.editor_href;
      if (draft && typeof href === 'string' && /^\/journeys\/[A-Za-z0-9_-]+(?:\?[^\\\s]*)?$/.test(href)) navigate(href);
    } catch (cause) {
      const stale = (cause as { status?: number }).status === 409;
      setConflict(stale); setConfirm(false); setError(stale ? 'The draft changed since Zidi prepared this edit. Ask for a fresh edit before applying.' : cause instanceof Error ? cause.message : 'Could not apply this draft. Please try again.');
    } finally { setBusy(false); }
  }
  async function discard() {
    if (disabled) return;
    setBusy(true); setError('');
    try { const response = await assistantApi.rejectProposal(proposal.id); setStatus(response.status); }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'Could not discard this proposal.'); }
    finally { setBusy(false); }
  }
  return <section className="zidi-draft experience-review" aria-label={draft ? 'Experience draft review' : 'Experience edit review'}>
    <header><h3>{draft ? 'Review experience draft' : 'Review experience edit'}</h3>{draft && <Badge>{experienceModeLabel(draft.mode)}</Badge>}<p>{proposal.summary}</p></header>
    <p className="zidi-assistant-muted">Zidi only saves drafts. Finish validation, publishing, activation and binding to a number in the editor.</p>
    {status === 'applied' ? <p role="status">Draft saved in Flow Studio.</p> : status === 'rejected' ? <p role="status">Proposal discarded.</p> : expired ? <p role="status">This proposal expired. Ask Zidi for a fresh draft.</p> : null}
    <fieldset className="zidi-draft-fields" disabled={disabled || conflict}>
      {draft && <><Field label="Experience name"><Input value={draft.name} maxLength={120} onChange={event => setPayload({ ...draft, name: event.target.value })}/></Field><Field label="Purpose"><Textarea value={draft.purpose} onChange={event => setPayload({ ...draft, purpose: event.target.value })}/></Field><Field label="Entry keyword"><Input value={draft.entry_keyword} maxLength={48} onChange={event => setPayload({ ...draft, entry_keyword: event.target.value })}/></Field></>}
      {edit && <><h4>Proposed changes</h4><ul>{edit.changes.map((change, index) => <li key={index}>{change}</li>)}</ul><h4>Before / after outline</h4>{!beforeSteps.length && <p className="zidi-assistant-muted">Previous outline is unavailable. Review the proposed steps below.</p>}<ol className="experience-outline">{outlineDiff(beforeSteps, edit.steps).map((change, index) => <li key={index}><Badge>{change.kind}</Badge>{change.before && <div><small>Before</small><strong>{change.before.title}</strong><p>{change.before.summary}</p></div>}{change.after && <div><small>After</small><strong>{change.after.title}</strong><p>{change.after.summary}</p></div>}</li>)}</ol></>}
      {draft && <><h4>Step outline</h4><ol className="experience-outline">{draft.steps.map(step => <li key={step.key}><StepIcon type={step.type}/><div><strong>{step.title}</strong><p>{step.summary}</p><small>{step.type.replace(/_/g, ' ')}</small></div>{!step.required && !step.locked && step.optional !== false && <Button size="sm" variant="ghost" icon={Trash2} aria-label={`Remove ${step.title}`} onClick={() => setPayload({ ...draft, steps: draft.steps.filter(item => item.key !== step.key) })}>Remove</Button>}</li>)}</ol></>}
    </fieldset>
    <ValidationSummary validation={payload.validation}/>
    {draft && <section className="experience-outline-preview" aria-label="Outline preview"><h4>{draft.mode === 'whatsapp_flow' ? 'Flow screens outline' : 'Outline preview'}</h4><p className="zidi-assistant-muted">Outline preview only. Review the full experience in the editor.</p>{draft.mode === 'whatsapp_flow' ? <ol>{draft.steps.map(step => <li key={step.key}><strong>{step.title}</strong><p>{step.summary}</p></li>)}</ol> : <WhatsAppPhone businessName={draft.name || 'Your business'} label="Outline preview"><WhatsAppThread lines={draft.steps.map(step => ({ from: 'bot', message: { type: 'text', text: `${step.title}\n${step.summary}` } }))}/></WhatsAppPhone>}</section>}
    {error && <ErrorState title="Draft could not be updated" body={error}/>}
    {conflict && <Button onClick={() => onRefine?.('Ask for a fresh edit based on the latest draft.')}>Ask for a fresh edit</Button>}
    {(!canWrite || !canApply) && <p role="note">Your role cannot apply experience changes. Ask someone with bot.manage permission.</p>}
    {status === 'pending' && !expired && <div className="zidi-draft-actions"><Button variant="primary" disabled={disabled || !canApply || conflict} loading={busy} onClick={() => setConfirm(true)}>{applyLabel}</Button><Button disabled={disabled} onClick={() => onRefine?.()}>Refine</Button><Button disabled={disabled} onClick={() => void discard()}>Discard</Button></div>}
    <Modal open={confirm} title={draft ? 'Create this draft in Flow Studio?' : 'Apply these changes to the draft?'} description="This saves a draft only. You finish publishing and activation in the editor." onClose={() => !busy && setConfirm(false)} footer={<><Button disabled={busy} onClick={() => setConfirm(false)}>Cancel</Button><Button variant="primary" disabled={disabled || !canApply || conflict} loading={busy} onClick={() => void apply()}>Confirm apply</Button></>}/>
  </section>;
}
export function ExperienceDraftReview(props: ExperienceReviewProps<ExperienceDraftProposal>) { return ExperienceReview(props); }
export function ExperienceEditReview(props: ExperienceReviewProps<ExperienceEditProposal>) { return ExperienceReview(props); }
