import { forwardRef, useEffect, useId, useRef, useState, type ButtonHTMLAttributes, type FormEvent, type HTMLAttributes, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { useStagger, reducedMotion } from "./motion";
import { createPortal } from "react-dom";
import { Link } from "react-router-dom";
import { AlertTriangle, ArrowUpRight, Check, ChevronDown, ChevronRight, Inbox, RotateCw, Search, X, type LucideIcon } from "lucide-react";

export function Page({
  title,
  description,
  help,
  actions,
  breadcrumbs,
  eyebrow,
  children,
}: {
  title: string;
  eyebrow?: string;
  description?: string;
  help?: string;
  actions?: ReactNode;
  breadcrumbs?: Array<{ label: string; to?: string }>;
  children: ReactNode;
}) {
  const contentRef = useRef<HTMLElement>(null);
  useStagger(contentRef);
  return (
    <section ref={contentRef} className="content" data-page={title.toLowerCase().replace(/[^a-z0-9]+/g, "-")}>
      {breadcrumbs?.length ? (
        <nav className="breadcrumbs" aria-label="Breadcrumb">
          {breadcrumbs.map((item, index) => (
            <span key={`${item.label}-${index}`}>
              {index > 0 ? <ChevronRight size={14} aria-hidden="true" /> : null}
              {item.to ? <Link to={item.to}>{item.label}</Link> : <span aria-current="page">{item.label}</span>}
            </span>
          ))}
        </nav>
      ) : null}
      <div className="page-header">
        <div>
          {eyebrow ? <span className="page-eyebrow">{eyebrow}</span> : null}
          <h1>{title}</h1>
          {description ? <p>{description}</p> : null}
          {help ? <p className="help-text">{help}</p> : null}
        </div>
        {actions ? <div className="page-actions">{actions}</div> : null}
      </div>
      {children}
    </section>
  );
}

export function Flash({ message, tone = "error" }: { message?: string; tone?: "error" | "success" | "info" }) {
  const [visible, setVisible] = useState(Boolean(message));
  useEffect(() => {
    setVisible(Boolean(message));
    if (!message || tone !== "success") return;
    const timer = window.setTimeout(() => setVisible(false), 4500);
    return () => window.clearTimeout(timer);
  }, [message, tone]);
  if (!message || !visible) return null;
  return <p className={`flash flash-${tone}`} role={tone === "error" ? "alert" : "status"}>{message}</p>;
}

export function EmptyState({
  title,
  body,
  action,
  icon: Icon = Inbox,
}: {
  title: string;
  body?: string;
  action?: ReactNode;
  icon?: LucideIcon;
}) {
  return (
    <div className="empty-state">
      <span className="empty-state__art" aria-hidden="true"><Icon size={22} /><i /></span>
      <strong>{title}</strong>
      {body ? <span>{body}</span> : null}
      {action}
    </div>
  );
}

/** Zidi loader: the three bars of the Zidi mark filling in turn. */
export function ZidiLoader({ size = 20, label, className = "" }: { size?: number; label?: string; className?: string }) {
  return (
    <span className={`zidi-loader ${className}`.trim()} style={{ width: size, height: size }} role={label ? "status" : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
      <i /><i /><i />
    </span>
  );
}

export function LoadingState({ label = "Loading", detail = "This should only take a moment." }: { label?: string; detail?: string }) {
  return (
    <div className="loading-state" role="status" aria-live="polite">
      <ZidiLoader size={28} />
      <div>
        <strong>{label}</strong>
        {detail ? <span>{detail}</span> : null}
      </div>
    </div>
  );
}

export function ErrorState({ title = "Something went wrong", body, onRetry, retryLabel = "Try again" }: { title?: string; body?: string; onRetry?: () => void; retryLabel?: string }) {
  return (
    <div className="error-state" role="alert">
      <span className="error-state__art" aria-hidden="true"><AlertTriangle size={20} /></span>
      <div>
        <strong>{title}</strong>
        {body ? <span>{body}</span> : null}
      </div>
      {onRetry ? <Button variant="secondary" size="sm" icon={RotateCw} onClick={onRetry}>{retryLabel}</Button> : null}
    </div>
  );
}

export function SkeletonRows({ rows = 4 }: { rows?: number }) {
  return (
    <div className="skeleton-list" aria-label="Loading content" role="status">
      {Array.from({ length: rows }, (_, index) => <span key={index} className="skeleton-row" />)}
    </div>
  );
}

export function StatusDot({ live, label }: { live: boolean; label: string }) {
  return (
    <span className={`status-dot ${live ? "live" : "offline"}`}>
      <i aria-hidden="true" />
      <span key={`${live}-${label}`} className="z-status-content">{label}</span>
    </span>
  );
}

export function Badge({ children, tone = "neutral" }: { children: ReactNode; tone?: "neutral" | "success" | "warning" | "danger" | "info" }) {
  return <span className={`badge tone-${tone}`}><span key={`${tone}-${typeof children === "string" ? children : ""}`} className="z-status-content">{children}</span></span>;
}

export function Help({ children }: { children: ReactNode }) {
  return <p className="help-text">{children}</p>;
}

export function Card({ children, className = "", ...props }: { children: ReactNode; className?: string } & HTMLAttributes<HTMLElement>) {
  return <article className={`panel ${className}`} {...props}>{children}</article>;
}

export function SectionHeader({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return (
    <div className="subsection-header">
      <div><h2>{title}</h2>{description ? <p>{description}</p> : null}</div>
      {action ? <div className="page-actions">{action}</div> : null}
    </div>
  );
}

export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger" | "dark";

export function Button({ icon: Icon, loading, children, className = "", variant, size, ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { icon?: LucideIcon; loading?: boolean; variant?: ButtonVariant; size?: "sm" | "md" | "lg" }) {
  const classes = [variant && variant !== "secondary" ? variant : "", size && size !== "md" ? `size-${size}` : "", className].filter(Boolean).join(" ");
  return (
    <button {...props} className={classes || undefined} disabled={props.disabled || loading} aria-busy={loading || undefined}>
      {loading ? <ZidiLoader size={16} /> : Icon ? <Icon size={16} aria-hidden="true" /> : null}
      <span>{children}</span>
    </button>
  );
}

/* ---------- Form controls ---------- */

export function Field({ label, hint, error, children, className = "", full }: { label: ReactNode; hint?: ReactNode; error?: string; children: ReactNode; className?: string; full?: boolean }) {
  return (
    <label className={`z-field${full ? " full" : ""}${error ? " has-error" : ""} ${className}`.trim()}>
      <span className="z-field__label">{label}</span>
      {children}
      {error ? <span className="z-field__error" role="alert">{error}</span> : hint ? <span className="z-field__hint">{hint}</span> : null}
    </label>
  );
}

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement> & { icon?: LucideIcon }>(function Input({ icon: Icon, className = "", ...props }, ref) {
  if (!Icon) return <input ref={ref} className={`z-input ${className}`.trim()} {...props} />;
  return <span className="z-input-wrap"><Icon size={16} aria-hidden="true" /><input ref={ref} className={`z-input has-icon ${className}`.trim()} {...props} /></span>;
});

export type SelectOption = { value: string; label: string; disabled?: boolean };

/** Native select (keyboard, screen readers and mobile pickers stay intact) with the Zidi field styling. */
export const Select = forwardRef<HTMLSelectElement, SelectHTMLAttributes<HTMLSelectElement> & { options?: SelectOption[]; placeholder?: string }>(function Select({ options, placeholder, className = "", children, ...props }, ref) {
  return (
    <span className="z-select">
      <select ref={ref} className={className || undefined} {...props}>
        {placeholder ? <option value="" disabled={props.required}>{placeholder}</option> : null}
        {options ? options.map((option) => <option key={option.value} value={option.value} disabled={option.disabled}>{option.label}</option>) : children}
      </select>
      <ChevronDown size={16} aria-hidden="true" />
    </span>
  );
});

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement>>(function Textarea({ className = "", ...props }, ref) {
  return <textarea ref={ref} className={`z-textarea ${className}`.trim()} {...props} />;
});

export const IconButton = forwardRef<HTMLButtonElement, Omit<ButtonHTMLAttributes<HTMLButtonElement>, "children"> & { label: string; icon: LucideIcon }>(function IconButton({ label, icon: Icon, className = "", ...props }, ref) {
  return <button {...props} ref={ref} type={props.type ?? "button"} className={`icon-button ${className}`} aria-label={label} title={label}><Icon size={17} aria-hidden="true" /></button>;
});

export function Tabs({ value, onChange, items, label }: { value: string; onChange: (value: string) => void; items: Array<{ value: string; label: string; count?: number }>; label: string }) {
  return (
    <div className="tabs" role="tablist" aria-label={label}>
      {items.map((item) => <button key={item.value} type="button" role="tab" tabIndex={value === item.value ? 0 : -1} onKeyDown={(event) => { const current = items.findIndex(entry => entry.value === item.value); const next = event.key === "ArrowRight" ? (current + 1) % items.length : event.key === "ArrowLeft" ? (current - 1 + items.length) % items.length : event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : -1; if (next >= 0) { event.preventDefault(); onChange(items[next].value); (event.currentTarget.parentElement?.children[next] as HTMLElement)?.focus(); } }} aria-selected={value === item.value} className={value === item.value ? "active" : ""} onClick={() => onChange(item.value)}>{item.label}{item.count !== undefined ? <span>{item.count}</span> : null}</button>)}
    </div>
  );
}

const EXIT_MS = 220;

/** Keeps an overlay mounted while its exit animation plays. */
function usePresence(open: boolean) {
  const [mounted, setMounted] = useState(open);
  const [phase, setPhase] = useState<"enter" | "open" | "exit">(open ? "open" : "exit");
  useEffect(() => {
    if (open) {
      setMounted(true);
      setPhase("enter");
      let nextFrame = 0;
      const frame = requestAnimationFrame(() => { nextFrame = requestAnimationFrame(() => setPhase("open")); });
      return () => { cancelAnimationFrame(frame); cancelAnimationFrame(nextFrame); };
    }
    if (!mounted) return;
    setPhase("exit");
    const duration = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--z-duration-base"));
    const timer = window.setTimeout(() => setMounted(false), reducedMotion() ? 0 : Number.isFinite(duration) ? duration : EXIT_MS);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  return { mounted, phase };
}

/** Holds the last open content so a closing sheet does not flash an empty state. */
function useLatchedChildren(open: boolean, children: ReactNode) {
  const latched = useRef(children);
  if (open) latched.current = children;
  return open ? children : latched.current;
}

function useDialogFocus(open: boolean, onClose: () => void) {
  const closeRef = useRef<HTMLButtonElement>(null);
  const callback = useRef(onClose);
  callback.current = onClose;
  useEffect(() => {
    if (!open) return;
    const previous = document.activeElement as HTMLElement | null;
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    closeRef.current?.focus();
    function onKey(event: KeyboardEvent) {
      const dialog = closeRef.current?.closest('[role="dialog"]');
      const dialogs = document.querySelectorAll('[role="dialog"]');
      if (!dialog || dialog !== dialogs[dialogs.length - 1]) return;
      if (event.key === "Escape") { event.preventDefault(); callback.current(); }
      if (event.key !== "Tab") return;
      const focusable = Array.from(dialog.querySelectorAll<HTMLElement>('a[href],button,input,select,textarea,[tabindex]')).filter(el => el.tabIndex >= 0 && !el.matches(":disabled") && el.getClientRects().length);
      const first = focusable[0], last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus(); }
      else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus(); }
    }
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = overflow;
      if (previous?.isConnected) previous.focus();
    };
  }, [open]);
  return closeRef;
}

export function Modal({ open, title, description, onClose, children, footer, danger = false }: { open: boolean; title: string; description?: string; onClose: () => void; children?: ReactNode; footer?: ReactNode; danger?: boolean }) {
  const titleID = useId();
  const descriptionID = useId();
  const closeRef = useDialogFocus(open, onClose);
  const { mounted, phase } = usePresence(open);
  const body = useLatchedChildren(open, children);
  const foot = useLatchedChildren(open, footer);
  if (!mounted) return null;
  const closing = !open;
  return createPortal(
    <div className="modal-backdrop" data-state={phase} aria-hidden={closing || undefined} {...(closing ? ({ inert: "" } as Record<string, string>) : {})} onMouseDown={(event) => event.target === event.currentTarget && onClose()}>
      <section className="modal" role={closing ? undefined : "dialog"} aria-modal={closing ? undefined : true} aria-labelledby={titleID} aria-describedby={description ? descriptionID : undefined}>
        <div className="modal-head">
          <div className={danger ? "modal-symbol danger" : "modal-symbol"}>{danger ? <AlertTriangle size={20} aria-hidden="true" /> : <Check size={20} aria-hidden="true" />}</div>
          <div><h2 id={titleID}>{title}</h2>{description ? <p id={descriptionID}>{description}</p> : null}</div>
          <IconButton ref={closeRef} label="Close dialog" icon={X} onClick={onClose} />
        </div>
        {body ? <div className="modal-body">{body}</div> : null}
        {foot ? <div className="modal-footer">{foot}</div> : null}
      </section>
    </div>,
    document.body,
  );
}

/** Side sheet that slides in from the right (bottom on phones) and slides back out on close. */
export function Sheet({
  open,
  title,
  description,
  onClose,
  children,
  footer,
  size = "md",
}: {
  open: boolean;
  title: string;
  description?: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  size?: "md" | "lg";
}) {
  const titleID = useId();
  const descriptionID = useId();
  const closeRef = useDialogFocus(open, onClose);
  const { mounted, phase } = usePresence(open);
  const body = useLatchedChildren(open, children);
  const foot = useLatchedChildren(open, footer);
  const heading = useLatchedChildren(open, title) as string;
  if (!mounted) return null;
  const closing = !open;
  return createPortal(
    <div className="drawer-backdrop" data-state={phase} aria-hidden={closing || undefined} {...(closing ? ({ inert: "" } as Record<string, string>) : {})} onMouseDown={(event) => event.target === event.currentTarget && onClose()}>
      <aside className={`drawer sheet sheet--${size}`} role={closing ? undefined : "dialog"} aria-modal={closing ? undefined : true} aria-labelledby={titleID} aria-describedby={description ? descriptionID : undefined}>
        <div className="drawer-head">
          <div>
            <h2 id={titleID}>{heading}</h2>
            {description ? <p id={descriptionID}>{description}</p> : null}
          </div>
          <IconButton ref={closeRef} label="Close panel" icon={X} onClick={onClose} />
        </div>
        <div className="sheet-body">{body}</div>
        {foot ? <div className="sheet-footer">{foot}</div> : null}
      </aside>
    </div>,
    document.body,
  );
}

/** Kept for existing callers; Drawer is the Zidi Sheet. */
export const Drawer = Sheet;

export function ConfirmButton({
  label,
  confirm,
  onConfirm,
  tone = "default",
}: {
  label: string;
  confirm: string;
  onConfirm: () => void;
  tone?: "default" | "danger";
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className={tone === "danger" ? "danger" : undefined} onClick={() => setOpen(true)}>{label}</button>
      <Modal open={open} title={label} description={confirm} danger={tone === "danger"} onClose={() => setOpen(false)} footer={<><button type="button" className="ghost" onClick={() => setOpen(false)}>Cancel</button><button type="button" className={tone === "danger" ? "danger" : "primary"} onClick={() => { setOpen(false); onConfirm(); }}>{label}</button></>} />
    </>
  );
}

export function SearchField({
  value,
  onChange,
  placeholder,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
}) {
  return (
    <label className="search-control">
      <Search size={16} aria-hidden="true" />
      <span className="sr-only">{placeholder}</span>
      <input className="search-field" value={value} placeholder={placeholder} onChange={(event) => onChange(event.target.value)} />
    </label>
  );
}

export function FilterBar({ children }: { children: ReactNode }) {
  return <div className="filter-bar" role="search">{children}</div>;
}

export type MetricTone = "brand" | "success" | "info" | "neutral" | "warning";

export function Metric({
  label,
  value,
  hint,
  to,
  icon: Icon,
  tone = "neutral",
  prefix,
  dot,
}: {
  label: string;
  value: ReactNode;
  hint?: string;
  to?: string;
  icon?: LucideIcon;
  tone?: MetricTone;
  prefix?: string;
  dot?: "success" | "warning" | "danger" | "info" | "neutral";
}) {
  const body = (
    <>
      <span className="metric-card__label">
        {Icon ? <span className={`metric-card__icon tone-${tone}`} aria-hidden="true"><Icon size={16} /></span> : null}
        {label}
      </span>
      <strong>{prefix ? <small className="metric-card__prefix">{prefix}</small> : null}{value}</strong>
      {hint ? <p>{dot ? <i className={`metric-card__dot tone-${dot}`} aria-hidden="true" /> : null}{hint}{to ? <ArrowUpRight className="metric-card__go" size={14} aria-hidden="true" /> : null}</p> : null}
    </>
  );
  if (to) {
    return (
      <Link className="metric-card" to={to}>
        {body}
      </Link>
    );
  }
  return <article className="metric-card">{body}</article>;
}

/** Connected stat cells: four across, two-by-two on medium widths, one column on phones. */
export function MetricStrip({ children, label, className = "" }: { children: ReactNode; label?: string; className?: string }) {
  return <div className={`metric-strip ${className}`.trim()} role={label ? "group" : undefined} aria-label={label}>{children}</div>;
}

export function FormGrid({ children, onSubmit, title }: { children: ReactNode; onSubmit?: (event: FormEvent) => void | Promise<void>; title?: string }) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    if (!onSubmit) return;
    event.preventDefault();
    if (saving) return;
    setSaving(true); setError("");
    try { await onSubmit(event); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "Changes could not be saved. Please try again."); }
    finally { setSaving(false); }
  }
  return (
    <form className="form-grid" onSubmit={submit} aria-busy={saving}>
      {title ? <strong className="form-grid__title">{title}</strong> : null}
      {error ? <p className="flash flash-error full" role="alert">{error}</p> : null}
      <fieldset className="form-fields" disabled={saving}>{children}</fieldset>
      {saving ? <span className="full muted" role="status">Saving changes…</span> : null}
    </form>
  );
}

export function SetupItem({
  complete,
  label,
  to,
  description,
}: {
  complete: boolean;
  label: string;
  to?: string;
  description?: string;
}) {
  const content = (
    <>
      <span className={complete ? "check done" : "check"}>{complete ? "✓" : ""}</span>
      <span>
        <strong>{label}</strong>
        {description ? <em>{description}</em> : null}
      </span>
    </>
  );
  if (to) {
    return (
      <Link className={`setup-item ${complete ? "complete" : ""}`} to={to}>
        {content}
      </Link>
    );
  }
  return <div className={`setup-item ${complete ? "complete" : ""}`}>{content}</div>;
}

export function LearnMore({ href, children }: { href: string; children: ReactNode }) {
  return (
    <Link className="learn-more" to={href}>
      {children}
    </Link>
  );
}
