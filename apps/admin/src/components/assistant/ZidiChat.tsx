import { useEffect, useRef, useState } from 'react';
import { Paperclip, Send, X } from 'lucide-react';
import { Button, ErrorState, Field, IconButton, SkeletonRows, Textarea, ZidiLoader } from '../ui';
import { ZidiCommerceSymbol } from '../brand/ZidiCommerceLogo';
import { assistantApi, type Capabilities, type Message, type Proposal, type Surface } from './api';
import { CatalogueDraftReview } from './CatalogueDraftReview';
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
export function ChatMessage({ message }: { message: Message }) {
  return <article className={`zidi-message zidi-message--${message.role}`}>
    {message.role === 'assistant' && <span className="zidi-avatar"><ZidiCommerceSymbol /></span>}
    <div><strong className="sr-only">{message.role === 'assistant' ? 'Zidi' : 'You'}</strong><p>{message.content}</p>{message.attachments?.length > 0 && <ul className="zidi-attachment-list">{message.attachments.map((file, index) => <li key={index}><Paperclip size={14} aria-hidden="true" />{file.name}</li>)}</ul>}</div>
  </article>;
}
export type ZidiChatProps = { surface: Surface; page?: string; intro: string; suggestedPrompts: string[]; onApplied?: () => void };
export function ZidiChat({ surface, page, intro, suggestedPrompts, onApplied }: ZidiChatProps) {
  const [session, setSession] = useState('');
  const [capabilities, setCapabilities] = useState<Capabilities>();
  const [messages, setMessages] = useState<Message[]>([]);
  const [proposals, setProposals] = useState<Proposal[]>([]);
  const [text, setText] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const [error, setError] = useState('');
  const [fileError, setFileError] = useState('');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [dragging, setDragging] = useState(false);
  const log = useRef<HTMLDivElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const composer = useRef<HTMLTextAreaElement>(null);
  const sending = useRef(false);
  useEffect(() => {
    let active = true;
    setLoading(true); setError(''); setSession(''); setMessages([]); setProposals([]); setCapabilities(undefined);
    async function initialize() {
      try {
        const caps = await assistantApi.capabilities();
        const created = await assistantApi.createSession(surface, page);
        const history = await assistantApi.messages(created.id);
        const ids = [...new Set(history.map(message => message.proposal_id).filter((id): id is string => !!id))];
        const drafts = await Promise.all(ids.map(id => assistantApi.proposal(id)));
        if (active) { setCapabilities(caps); setSession(created.id); setMessages(history); setProposals(drafts); }
      } catch (cause) { if (active) setError(cause instanceof Error ? cause.message : 'Could not open Zidi. Please try again.'); }
      finally { if (active) setLoading(false); }
    }
    void initialize();
    return () => { active = false; };
  }, [surface, page, attempt]);
  useEffect(() => { if (log.current) log.current.scrollTop = log.current.scrollHeight; }, [messages, busy, proposals]);
  function addFiles(incoming: File[]) {
    const combined = [...files, ...incoming];
    const invalid = validateFiles(combined);
    setFileError(invalid);
    if (!invalid) setFiles(combined);
  }
  async function send() {
    if (sending.current || !session || (!text.trim() && !files.length)) return;
    sending.current = true; setBusy(true); setError('');
    try {
      const attachments = await Promise.all(files.map(encodeFile));
      const response = await assistantApi.send(session, text.trim(), attachments.length ? attachments : undefined);
      setMessages(previous => {
        const merged = new Map(previous.map(message => [message.id, message]));
        response.messages.forEach(message => merged.set(message.id, message));
        return [...merged.values()];
      });
      setText(''); setFiles([]); setFileError('');
      if (response.proposal) {
        const proposal = response.proposal;
        setProposals(previous => [...previous.filter(entry => entry.id !== proposal.id), proposal]);
      } else {
        const ids = [...new Set(response.messages.map(message => message.proposal_id).filter((id): id is string => !!id))];
        const drafts = await Promise.all(ids.map(id => assistantApi.proposal(id)));
        setProposals(previous => [...previous.filter(entry => !ids.includes(entry.id)), ...drafts]);
      }
    } catch (cause) { setError(cause instanceof Error ? cause.message : 'Could not send your message. Please try again.'); }
    finally { sending.current = false; setBusy(false); composer.current?.focus(); }
  }
  return <div className="zidi-chat">
    {capabilities && <ReadOnlyNote capabilities={capabilities} />}
    <div className="zidi-chat-log" ref={log} role="log" aria-label="Conversation with Zidi" aria-live="polite" aria-relevant="additions">
      <ChatMessage message={{ id: 'intro', role: 'assistant', content: intro, attachments: [], created_at: '' }} />
      {loading ? <SkeletonRows rows={2} /> : messages.map(message => <ChatMessage key={message.id} message={message} />)}
      {proposals.map(proposal => <CatalogueDraftReview key={proposal.id} proposal={proposal} canWrite={!!capabilities?.tools.some(tool => tool.mode === 'write')} onApplied={onApplied} />)}
      {busy && <div className="zidi-thinking" role="status"><ZidiLoader size={20} />Zidi is thinking…</div>}
    </div>
    {error && <ErrorState title={/too many|limit|429/i.test(error) ? 'Zidi needs a moment' : 'Could not complete your request'} body={error} onRetry={!session ? () => setAttempt(value => value + 1) : undefined} />}
    {!messages.length && !loading && <div className="zidi-prompts" aria-label="Suggested prompts">{suggestedPrompts.map(prompt => <Button key={prompt} variant="secondary" size="sm" disabled={busy || !session} onClick={() => { setText(prompt); composer.current?.focus(); }}>{prompt}</Button>)}</div>}
    <form className={`zidi-composer${dragging ? ' is-dragging' : ''}`} onSubmit={event => { event.preventDefault(); void send(); }} onDragOver={event => { event.preventDefault(); if (!busy) setDragging(true); }} onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node)) setDragging(false); }} onDrop={event => { event.preventDefault(); setDragging(false); if (!busy) addFiles(Array.from(event.dataTransfer.files)); }}>
      <Field label="Message Zidi"><Textarea ref={composer} value={text} disabled={busy || !session} rows={3} placeholder="Ask Zidi or drop files here…" onChange={event => setText(event.target.value)} onKeyDown={event => { if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); } }} /></Field>
      <ul className="zidi-attachment-list">{files.map((file, index) => <li key={`${file.name}-${index}`}><span>{file.name}</span><IconButton label={`Remove ${file.name}`} icon={X} disabled={busy} onClick={() => { setFiles(previous => previous.filter((_, item) => item !== index)); setFileError(''); }} /></li>)}</ul>
      {fileError && <ErrorState title="Check your attachments" body={fileError} />}
      <input ref={picker} className="sr-only" tabIndex={-1} type="file" aria-label="Choose attachments" multiple accept={ACCEPTED_FILES} disabled={busy || !session} onChange={event => { addFiles(Array.from(event.target.files ?? [])); event.target.value = ''; }} />
      <div className="zidi-composer-actions"><Button type="button" icon={Paperclip} disabled={busy || !session} onClick={() => picker.current?.click()}>Attach</Button><Button type="submit" variant="primary" icon={Send} loading={busy} disabled={!session || (!text.trim() && !files.length)}>Send</Button></div>
      <p className="help-text">Drop up to 5 files, 10 MB total. PDF, JPG, PNG, WebP, XLSX, CSV or DOCX. Shift+Enter for a new line.</p>
    </form>
  </div>;
}
