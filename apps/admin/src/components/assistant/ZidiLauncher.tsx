import { useEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { Minus, X } from 'lucide-react';
import { hasOrganization, useAuth } from '../../auth';
import { Badge, Button, IconButton } from '../ui';
import { ZidiCommerceSymbol } from '../brand/ZidiCommerceLogo';
import { ZidiChat } from './ZidiChat';
import type { Capabilities } from './api';
import { roleChipText, suggestedPromptsFor } from './context';
import { useZidi } from './ZidiProvider';
import './launcher.css';

export function ZidiLauncher() {
  const { user } = useAuth();
  return hasOrganization(user) ? <OrganizationZidiLauncher /> : null;
}

function OrganizationZidiLauncher() {
  const { user } = useAuth();
  const { pathname } = useLocation();
  const { open, activated, request, openZidi, closeZidi } = useZidi();
  const [capabilities, setCapabilities] = useState<Capabilities>();
  const [busy, setBusy] = useState(false);
  const [unread, setUnread] = useState(false);
  const [greeting, setGreeting] = useState(false);
  const [newChatRequest, setNewChatRequest] = useState(0);
  const [reduced, setReduced] = useState(false);
  const [phone, setPhone] = useState(false);
  const orb = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLElement>(null);
  const wasOpen = useRef(false);
  const isOpen = useRef(open);
  isOpen.current = open;
  const greetingKey = `zidi-greeted:${user.organization_id}:${user.id}`;
  useEffect(() => {
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    const mobile = window.matchMedia('(max-width: 600px)');
    function update() { setReduced(reduce.matches); setPhone(mobile.matches); }
    update(); reduce.addEventListener('change', update); mobile.addEventListener('change', update);
    return () => { reduce.removeEventListener('change', update); mobile.removeEventListener('change', update); };
  }, []);
  useEffect(() => {
    try { if (localStorage.getItem(greetingKey)) return; localStorage.setItem(greetingKey, 'yes'); } catch { /* Greeting works without persistence. */ }
    setGreeting(true);
  }, [greetingKey]);
  useEffect(() => {
    if (!greeting) return;
    const timer = window.setTimeout(() => setGreeting(false), 6000);
    return () => window.clearTimeout(timer);
  }, [greeting]);
  useEffect(() => {
    if (open) { setUnread(false); setGreeting(false); }
    else if (wasOpen.current) orb.current?.focus();
    wasOpen.current = open;
  }, [open]);
  useEffect(() => {
    function key(event: KeyboardEvent) {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'j') {
        event.preventDefault(); if (isOpen.current) closeZidi(); else openZidi();
      }
      if (!isOpen.current) return;
      // Confirmation dialogs own Escape and focus while they are open.
      if (document.querySelector('.modal-backdrop')) return;
      if (event.key === 'Escape') { event.preventDefault(); closeZidi(); }
      if (event.key === 'Tab' && phone) {
        const items = Array.from(panel.current?.querySelectorAll<HTMLElement>('button,a[href],input,textarea,select') ?? []).filter(el => !el.matches(':disabled') && el.tabIndex >= 0 && el.getClientRects().length);
        const first = items[0], last = items[items.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
      }
    }
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  }, [phone, openZidi, closeZidi]);
  useEffect(() => {
    if (!open || !phone) return;
    const overflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => { document.body.style.overflow = overflow; };
  }, [open, phone]);
  function close() { closeZidi(); }
  return <div className="zidi-launcher" data-reduced-motion={reduced ? 'true' : 'false'}>
    {greeting && !open && <aside className="zidi-greeting" aria-label="Welcome from Zidi"><p>Hi, I'm Zidi. Ask me to update stock, find orders or explain anything.</p><IconButton label="Dismiss greeting" icon={X} onClick={() => setGreeting(false)} /></aside>}
    <button ref={orb} type="button" className={`zidi-orb${busy ? ' is-thinking' : ''}`} title="Ask Zidi (Ctrl/Cmd+J)" aria-label="Ask Zidi" aria-expanded={open} aria-controls="zidi-global-panel" onClick={() => open ? close() : openZidi()}>
      <span className="zidi-orb-mark" aria-hidden="true"><ZidiCommerceSymbol /></span>
      {unread && !open && <span className="zidi-unread" role="status"><span className="sr-only">Unread reply from Zidi</span></span>}
    </button>
    {activated && <>
      {phone && open && <button type="button" className="zidi-panel-scrim" aria-label="Close Zidi" onClick={close} />}
      <section ref={panel} id="zidi-global-panel" className={`zidi-floating-panel${phone ? ' drawer sheet' : ''}`} data-state={open ? 'open' : 'closed'} role="dialog" aria-modal={phone && open ? true : undefined} aria-labelledby="zidi-panel-title" aria-hidden={!open || undefined} {...(!open ? { inert: '' } : {})}>
        <header className="zidi-panel-header drawer-head">
          <span className="zidi-panel-mark" aria-hidden="true"><ZidiCommerceSymbol /></span>
          <div className="zidi-panel-heading"><h2 id="zidi-panel-title">Zidi</h2><Badge>{capabilities ? roleChipText(capabilities) : 'Your commerce assistant'}</Badge></div>
          <Button size="sm" variant="ghost" disabled={busy || !capabilities} onClick={() => setNewChatRequest(value => value + 1)}>New chat</Button>
          <IconButton label="Minimise Zidi" icon={Minus} onClick={close} />
          <IconButton label="Close Zidi" icon={X} onClick={close} />
        </header>
        <div className="zidi-panel-body sheet-body"><ZidiChat surface="app" page={pathname} intro="What can I help you with? Ask a question or let’s draft an update together." suggestedPrompts={suggestedPromptsFor(pathname, capabilities)} active={open} promptRequest={request} newChatRequest={newChatRequest} embeddedHeader onCapabilities={setCapabilities} onBusyChange={setBusy} onReply={() => { if (!isOpen.current) setUnread(true); }} onNavigate={() => { if (phone) close(); }} onApplied={result => window.dispatchEvent(new CustomEvent('zidi:applied', { detail: result }))} /></div>
      </section>
    </>}
  </div>;
}
