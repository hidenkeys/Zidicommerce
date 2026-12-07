import { useEffect, useRef, useState } from 'react';
import { Info, Paperclip, Send, X } from 'lucide-react';
import { Button, ErrorState, Field, IconButton, SkeletonRows, Textarea, ZidiLoader } from '../ui';
import { ZidiCommerceSymbol } from '../brand/ZidiCommerceLogo';
import { assistantApi, type Capabilities, type Message, type Proposal, type Surface, type ExperienceStep } from './api';
import { useAuth } from '../../auth';
import { hasPermission } from '../../lib/permissions';
import { ProposalReview } from './ProposalReview';
import { Link } from 'react-router-dom';
import { MarkdownLite } from './MarkdownLite';
import './assistant.css';

export const ACCEPTED_FILES = '.pdf,.jpg,.jpeg,.png,.webp,.xlsx,.csv,.docx';
export function validateFiles(files: File[]): string {
  if (files.length > 5) return 'Attach up to 5 files at a time.';
  if (files.some(file => !/\.(pdf|jpe?g|png|webp|xlsx|csv|docx)$/i.test(file.name))) return 'Choose a PDF, image (JPG, PNG or WebP), spreadsheet (XLSX or CSV), or Word document (DOCX).';
  if (files.reduce((total, file) => total + file.size, 0) > 10 * 1024 * 1024) return 'Your attachments are too large. Choose files totalling 10 MB or less.';
  return '';
}
function encodeFile(file: File): Promise<{ name: string; data: string }> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error(`Could not read ${file.name}. Please attach it again.`));
    reader.onload = () => resolve({ name: file.name, data: String(reader.result).split(',')[1] });
    reader.readAsDataURL(file);
  });
}
export function ReadOnlyNote({ capabilities }: { capabilities: Capabilities }) {
  return capabilities.tools.some(tool => tool.mode === 'write') ? null : <p className="zidi-readonly" role="note">Zidi can answer and analyse, but can’t change data for your role.</p>;
}
type LocalMessage = Message & { delivery?: 'pending' | 'failed'; failureReason?: string; failureStatus?: number };
export function ChatMessage({ message, onRetry, onEdit, retryDisabled = false, onNavigate }: { message: LocalMessage; onRetry?: () => void; onEdit?: () => void; retryDisabled?: boolean; onNavigate?: () => void }) {
  return <article className={`zidi-message zidi-message--${message.role}${message.delivery ? ` zidi-message--${message.delivery}` : ''}`}>
    {message.role === 'assistant' && <span className="zidi-avatar"><ZidiCommerceSymbol /></span>}
    <div><strong className="sr-only">{message.role === 'assistant' ? 'Zidi' : 'You'}</strong><MarkdownLite text={message.content} />{message.role === 'assistant' && message.actions?.length ? <div className="zidi-message-actions">{message.actions.filter(action => action.href.startsWith('/') && !action.href.startsWith('//') && !/[\\\s]/.test(action.href)).map((action, index) => <Link key={index} to={action.href} onClick={onNavigate}>{action.label}</Link>)}</div> : null}{message.attachments?.length > 0 && <ul className="zidi-attachment-list">{message.attachments.map((file, index) => <li key={index}><Paperclip size={14} aria-hidden="true" />{file.name}</li>)}</ul>}{message.delivery === 'pending' && <small role="status">Sending…</small>}{message.delivery === 'failed' && <div className="zidi-message-retry"><small>Message not sent{message.failureReason ? `: ${message.failureReason}` : "."}</small>{message.failureStatus && message.failureStatus >= 400 && message.failureStatus < 500 ? <Button size="sm" variant="ghost" disabled={retryDisabled} onClick={onEdit}>Edit message</Button> : <Button size="sm" variant="ghost" disabled={retryDisabled} onClick={onRetry}>Retry message</Button>}</div>}</div>
  </article>;
}
export type ZidiChatProps = { surface: Surface; page?: string; intro: string; suggestedPrompts: string[]; onApplied?: (result: Record<string, unknown>) => void; onCapabilities?: (capabilities: Capabilities) => void; onBusyChange?: (busy: boolean) => void; onReply?: () => void; onNavigate?: () => void; active?: boolean; promptRequest?: { prompt?: string; id: number }; newChatRequest?: number; embeddedHeader?: boolean; initialMessage?: string; beforeSteps?: ExperienceStep[]; allowExperienceApply?: boolean };
export function ZidiChat({ surface, page, intro, suggestedPrompts, onApplied, onCapabilities, onBusyChange, onReply, onNavigate, active = true, promptRequest, newChatRequest, embeddedHeader = false, initialMessage, beforeSteps, allowExperienceApply = true }: ZidiChatProps) {
  const { user } = useAuth();
  const storageKey = `zidi-session:${user.organization_id}:${user.id}:${surface}${surface === 'app' ? '' : `:${page ?? ''}`}`;
  const sessionPage = surface === 'app' ? undefined : page;
  const callbacks = useRef({ onCapabilities, onBusyChange, onReply });
  callbacks.current = { onCapabilities, onBusyChange, onReply };
  const [session, setSession] = useState('');
  const [capabilities, setCapabilities] = useState<Capabilities>();
  const [messages, setMessages] = useState<LocalMessage[]>([]);
  const [proposals, setProposals] = useState<Proposal[]>([]);
  const [text, setText] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const [error, setError] = useState('');
  const [fileError, setFileError] = useState('');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [helpOpen, setHelpOpen] = useState(false);
  const [narrow, setNarrow] = useState(false);
  const retries = useRef(new Map<string, { text: string; files: File[] }>());
  const forceNew = useRef(false);
  const [dragging, setDragging] = useState(false);
  const log = useRef<HTMLDivElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const composer = useRef<HTMLTextAreaElement>(null);
  const sending = useRef(false);
  const initialSent = useRef(false);
  useEffect(() => {
    let active = true;
    setLoading(true); setError(''); setSession(''); setMessages([]); setProposals([]); setCapabilities(undefined);
    async function initialize() {
      try {
        const caps = await assistantApi.capabilities();
        let id = '';
        if (!forceNew.current) { try { id = sessionStorage.getItem(storageKey) ?? ''; } catch { /* Storage may be unavailable. */ } }
        forceNew.current = false;
        let history: Message[] = [];
        if (id) {
          try { history = await assistantApi.messages(id); }
          catch (cause) { if ((cause as { status?: number }).status !== 404) throw cause; id = ''; }
        }
        if (!id) {
          const created = await assistantApi.createSession(surface, page);
          id = created.id;
          history = await assistantApi.messages(id);
        }
        if (!active) return;
        try { sessionStorage.setItem(storageKey, id); } catch { /* Continue without persistence. */ }
        const ids = [...new Set(history.map(message => message.proposal_id).filter((id): id is string => !!id))];
        const drafts = await Promise.all(ids.map(id => assistantApi.proposal(id)));
        if (active) { setCapabilities(caps); callbacks.current.onCapabilities?.(caps); setSession(id); setMessages(history); setProposals(drafts); }
      } catch (cause) { if (active) setError(cause instanceof Error ? cause.message : 'Could not open Zidi. Please try again.'); }
      finally { if (active) setLoading(false); }
    }
    void initialize();
    return () => { active = false; };
  }, [surface, sessionPage, storageKey, attempt]);
  useEffect(() => {
    const query = window.matchMedia('(max-width: 600px)');
    const update = () => setNarrow(query.matches);
    update(); query.addEventListener('change', update);
    return () => query.removeEventListener('change', update);
  }, []);
  useEffect(() => { if (log.current) log.current.scrollTop = log.current.scrollHeight; }, [messages, busy, proposals]);
  function addFiles(incoming: File[]) {
    const combined = [...files, ...incoming];
    const invalid = validateFiles(combined);
    setFileError(invalid);
    if (!invalid) setFiles(combined);
  }
  async function send(retryId?: string, initialText?: string) {
    const request = retryId ? retries.current.get(retryId) : { text: initialText ?? text.trim(), files: [...files] };
    if (sending.current || !session || !request || (!request.text && !request.files.length)) return;
    const optimisticId = retryId ?? `local-${Date.now()}-${Math.random()}`;
    retries.current.set(optimisticId, request);
    const optimistic: LocalMessage = { id: optimisticId, role: 'user', content: request.text, attachments: request.files.map(file => ({ name: file.name, mime: file.type, bytes: file.size })), created_at: new Date().toISOString(), delivery: 'pending' };
    setMessages(previous => retryId ? previous.map(message => message.id === retryId ? optimistic : message) : [...previous, optimistic]);
    if (!retryId) { setText(''); setFiles([]); setFileError(''); }
    sending.current = true; setBusy(true); callbacks.current.onBusyChange?.(true); setError('');
    try {
      const attachments = await Promise.all(request.files.map(encodeFile));
      const response = await assistantApi.send(session, request.text, attachments.length ? attachments : undefined, page);
      setMessages(previous => {
        const merged = new Map(previous.filter(message => message.id !== optimisticId).map(message => [message.id, message]));
        response.messages.forEach(message => merged.set(message.id, message));
        return [...merged.values()];
      });
      retries.current.delete(optimisticId);
      if (response.messages.some(message => message.role === 'assistant')) callbacks.current.onReply?.();
      if (response.proposal) {
        const proposal = response.proposal;
        setProposals(previous => [...previous.filter(entry => entry.id !== proposal.id), proposal]);
      } else {
        const ids = [...new Set(response.messages.map(message => message.proposal_id).filter((id): id is string => !!id))];
        try {
          const drafts = await Promise.all(ids.map(id => assistantApi.proposal(id)));
          setProposals(previous => [...previous.filter(entry => !ids.includes(entry.id)), ...drafts]);
        } catch {
          setError('Your message was sent, but the draft could not be loaded. Reload this conversation to try again.');
        }
      }
    } catch (cause) {
      setMessages(previous => previous.map(message => message.id === optimisticId ? { ...message, delivery: 'failed', failureReason: cause instanceof Error ? cause.message : 'Could not send your message. Please try again.', failureStatus: (cause as { status?: number } | null)?.status } : message));
      setError(cause instanceof Error ? cause.message : 'Could not send your message. Please try again.');
    }
    finally { sending.current = false; setBusy(false); callbacks.current.onBusyChange?.(false); if (activeRef.current) composer.current?.focus(); }
  }
  useEffect(() => {
    if (initialMessage && session && !loading && !initialSent.current) {
      initialSent.current = true;
      void send(undefined, initialMessage);
    }
  }, [initialMessage, session, loading]);
  const activeRef = useRef(active);
  activeRef.current = active;
  useEffect(() => { if (active && !loading) composer.current?.focus(); }, [active, loading]);
  useEffect(() => { if (promptRequest?.prompt) { setText(promptRequest.prompt); composer.current?.focus(); } }, [promptRequest?.id]);
  function editMessage(id: string) {
    const request = retries.current.get(id);
    if (!request || busy) return;
    setText(request.text); setFiles(request.files); setFileError(''); setError('');
    retries.current.delete(id);
    setMessages(previous => previous.filter(message => message.id !== id));
    composer.current?.focus();
  }
  function newChat() {
    if (sending.current || loading) return;
    forceNew.current = true;
    try { sessionStorage.removeItem(storageKey); } catch { /* Storage may be unavailable. */ }
    retries.current.clear(); setText(''); setFiles([]); setAttempt(value => value + 1);
  }
  useEffect(() => { if (newChatRequest) newChat(); }, [newChatRequest]);
  return <div className="zidi-chat">
    {!embeddedHeader && <div className="zidi-chat-header"><span>Conversation with Zidi</span><Button size="sm" variant="ghost" disabled={busy || loading} onClick={newChat}>New chat</Button></div>}
    {capabilities && <ReadOnlyNote capabilities={capabilities} />}
    <div className="zidi-chat-log" ref={log} role="log" aria-label="Conversation with Zidi" aria-live="polite" aria-relevant="additions">
      <ChatMessage message={{ id: 'intro', role: 'assistant', content: intro, attachments: [], created_at: '' }} />
      {loading ? <SkeletonRows rows={2} /> : messages.map(message => <ChatMessage key={message.id} message={message} onNavigate={onNavigate} retryDisabled={busy} onRetry={() => void send(message.id)} onEdit={() => editMessage(message.id)} />)}
      {proposals.map(proposal => <ProposalReview key={proposal.id} proposal={proposal} canWrite={!!capabilities?.tools.some(tool => tool.mode === 'write')} canApply={proposal.kind === 'experience_draft' || proposal.kind === 'experience_edit' ? allowExperienceApply && hasPermission(user.role, 'bot.manage') && !!capabilities?.tools.some(tool => tool.mode === 'write') : proposal.kind === 'catalogue_import' ? capabilities?.role === 'platform_admin' || capabilities?.role === 'merchant_admin' : !!capabilities?.tools.some(tool => tool.mode === 'write' && tool.name.includes(proposal.kind))} onApplied={onApplied} beforeSteps={beforeSteps} onRefine={prompt => { setText(prompt ?? 'Please refine this experience draft: '); composer.current?.focus(); }} />)}
      {busy && <div className="zidi-thinking" role="status"><ZidiLoader size={20} />{surface === 'flow_studio' ? 'Zidi is drafting your experience…' : 'Zidi is thinking…'}</div>}
    </div>
    {error && <ErrorState title={/too many|limit|429/i.test(error) ? 'Zidi needs a moment' : 'Could not complete your request'} body={error} onRetry={!session || error.startsWith('Your message was sent') ? () => setAttempt(value => value + 1) : undefined} />}
    {!messages.length && !loading && <div className="zidi-prompts" aria-label="Suggested prompts">{suggestedPrompts.map(prompt => <Button key={prompt} variant="secondary" size="sm" disabled={busy || !session} onClick={() => { if (/^upload/i.test(prompt)) picker.current?.click(); else { setText(prompt); composer.current?.focus(); } }}>{prompt}</Button>)}</div>}
    <form className={`zidi-composer${dragging ? ' is-dragging' : ''}`} onSubmit={event => { event.preventDefault(); void send(); }} onDragOver={event => { event.preventDefault(); if (!busy) setDragging(true); }} onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node)) setDragging(false); }} onDrop={event => { event.preventDefault(); setDragging(false); if (!busy) addFiles(Array.from(event.dataTransfer.files)); }}>
      <Field label="Message Zidi"><Textarea ref={composer} value={text} disabled={busy || !session} rows={narrow ? 2 : 3} placeholder="Ask Zidi or drop files here…" onChange={event => setText(event.target.value)} onKeyDown={event => { if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); } }} /></Field>
      <ul className="zidi-attachment-list">{files.map((file, index) => <li key={`${file.name}-${index}`}><span>{file.name}</span><IconButton label={`Remove ${file.name}`} icon={X} disabled={busy} onClick={() => { setFiles(previous => previous.filter((_, item) => item !== index)); setFileError(''); }} /></li>)}</ul>
      {fileError && <ErrorState title="Check your attachments" body={fileError} />}
      <input ref={picker} className="sr-only" tabIndex={-1} type="file" aria-label="Choose attachments" multiple accept={ACCEPTED_FILES} disabled={busy || !session} onChange={event => { addFiles(Array.from(event.target.files ?? [])); event.target.value = ''; }} />
      <div className="zidi-composer-actions"><Button type="button" icon={Paperclip} disabled={busy || !session} onClick={() => picker.current?.click()}>Attach</Button><Button type="submit" variant="primary" icon={Send} loading={busy} disabled={!session || (!text.trim() && !files.length)}>Send</Button></div>
      <Button className="zidi-composer-info" type="button" size="sm" variant="ghost" icon={Info} aria-expanded={helpOpen} onClick={() => setHelpOpen(value => !value)}>File and keyboard help</Button>
      <p className={`help-text${helpOpen ? ' is-open' : ''}`}>Drop up to 5 files, 10 MB total. PDF, JPG, PNG, WebP, XLSX, CSV or DOCX. Shift+Enter for a new line.</p>
    </form>
  </div>;
}
