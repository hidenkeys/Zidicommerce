import { useState, type FormEvent } from 'react';
import { apiPost } from '../api/client';
import { Card } from './ui';

export const businessKnowledgeKinds = [['faq', 'FAQ'], ['policy', 'Policy'], ['business_info', 'Business info'], ['delivery', 'Delivery'], ['returns', 'Returns'], ['warranty', 'Warranty'], ['location', 'Location'], ['payment_info', 'Payment info']] as const;
type Source = { id: string; chunks?: { status: string }[]; active_linked_knowledge_count?: number };
function fileData(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(',')[1]);
    reader.onerror = () => reject(new Error(`Could not read ${file.name}`));
    reader.readAsDataURL(file);
  });
}
export function BusinessKnowledgeAdd({ onAdded }: { onAdded: (message: string) => Promise<void> }) {
  const [mode, setMode] = useState('text');
  const [title, setTitle] = useState('');
  const [text, setText] = useState('');
  const [kind, setKind] = useState('');
  const [autoApprove, setAutoApprove] = useState(true);
  const [files, setFiles] = useState<File[]>([]);
  const [fileKey, setFileKey] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function submit(event: FormEvent) {
    event.preventDefault(); setError(''); setBusy(true);
    try {
      let sources: Source[];
      if (mode === 'text') {
        sources = [(await apiPost<Source>('/document-sources', { title, raw_text: text, source_type: 'pasted_text', kind: kind || undefined, auto_approve: autoApprove })).data];
      } else {
        if (files.length < 1 || files.length > 10) throw new Error('Choose between 1 and 10 documents.');
        if (files.some(file => file.size > 10 * 1024 * 1024)) throw new Error('Each document must be 10 MB or smaller.');
        if (files.reduce((total, file) => total + file.size, 0) > 20 * 1024 * 1024) throw new Error('Documents must total 20 MB or less.');
        const uploads = await Promise.all(files.map(async file => ({ name: file.name, data: await fileData(file) })));
        sources = (await apiPost<Source[]>('/document-sources/upload', { files: uploads, kind: kind || undefined, auto_approve: autoApprove })).data;
      }
      const chunks = sources.reduce((total, source) => total + (source.chunks?.length ?? 0), 0);
      const active = sources.reduce((total, source) => total + (source.active_linked_knowledge_count ?? source.chunks?.filter(chunk => chunk.status === 'approved').length ?? 0), 0);
      await onAdded(`${sources.length} document${sources.length === 1 ? '' : 's'} added. ${autoApprove ? `${active} knowledge ${active === 1 ? 'entry' : 'entries'} ready to use.` : `${chunks} ${chunks === 1 ? 'chunk' : 'chunks'} awaiting review.`}`);
      setTitle(''); setText(''); setFiles([]); setFileKey(value => value + 1);
    } catch (cause) { setError(cause instanceof Error ? cause.message : 'Could not add business knowledge.'); }
    finally { setBusy(false); }
  }
  return <Card><h3>Add business knowledge</h3><p className="muted">Give Zidi the facts and answers your customers need.</p>
    <form className="form-grid" onSubmit={submit}>
      <div className="full filter-bar" role="group" aria-label="How to add business knowledge"><button type="button" aria-pressed={mode === 'text'} className={mode === 'text' ? 'primary' : 'ghost'} onClick={() => setMode('text')}>Type it</button><button type="button" aria-pressed={mode === 'upload'} className={mode === 'upload' ? 'primary' : 'ghost'} onClick={() => setMode('upload')}>Upload documents</button></div>
      {mode === 'text' ? <><label className="full">Knowledge title<input required maxLength={200} value={title} onChange={event => setTitle(event.target.value)} placeholder="Delivery and returns" /></label><label className="full">Business knowledge<textarea required rows={8} value={text} onChange={event => setText(event.target.value)} placeholder="Tell us about your business: FAQs, terms and conditions, delivery, returns, anything customers ask" /></label></> : <div className="full"><label>Documents<input key={fileKey} type="file" multiple accept=".pdf,.docx,.txt,.md" onChange={event => setFiles(Array.from(event.target.files ?? []))} /></label><p className="muted">PDF, Word, text or Markdown. Up to 10 files, 10 MB each, 20 MB total.</p>{files.length > 0 && <ul aria-label="Chosen documents">{files.map((file, index) => <li key={`${file.name}-${index}`}>{file.name} ({Math.ceil(file.size / 1024)} KB)</li>)}</ul>}</div>}
      <label>Knowledge kind<select value={kind} onChange={event => setKind(event.target.value)}><option value="">Detect automatically</option>{businessKnowledgeKinds.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
      <label className="full"><span><input type="checkbox" checked={autoApprove} onChange={event => setAutoApprove(event.target.checked)} /> Use straight away (skip review)</span></label>
      {error && <p className="full" role="alert">{error}</p>}
      <div className="full"><button type="submit" disabled={busy || (mode === 'upload' && !files.length)}>{busy ? 'Adding knowledge…' : mode === 'upload' ? 'Upload and save' : 'Save business knowledge'}</button></div>
    </form>
  </Card>;
}
