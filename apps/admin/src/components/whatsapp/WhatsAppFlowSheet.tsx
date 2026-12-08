import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ImageIcon } from "lucide-react";
import { parseFlowScreens, previewURL, type FlowComponent, type WhatsAppOption } from "./model";
import { PreviewSheet } from "./PreviewSheet";
import "./whatsapp-preview.css";

type Props = { compilation?: Record<string, unknown>; screenId?: string; prompt?: string; options?: WhatsAppOption[]; screenData?: Record<string, unknown>; busy: boolean; submit: (id: string, label: string) => void; onClose?: () => void; resetKey?: string };
const text = (value: unknown) => typeof value === "string" ? value : "";
// Render the supported inline markdown as React nodes; raw HTML is always text.
function markdown(source: string): ReactNode[] {
  return source.split(/(\[[^\]]+\]\(https?:\/\/[^\s)]+\)|\*\*\*[^*]+\*\*\*|~~[^~]+~~|\*\*[^*]+\*\*|__[^_]+__|\*[^*]+\*|_[^_]+_|`[^`]+`)/g).map((part, index) => {
    const link = part.match(/^\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)$/);
    if (link) { const href = previewURL(link[2]); return href ? <a key={index} href={href} target="_blank" rel="noopener noreferrer">{markdown(link[1])}</a> : part; }
    if (part.startsWith("***") && part.endsWith("***")) return <strong key={index}><em>{markdown(part.slice(3, -3))}</em></strong>;
    if (part.startsWith("~~") && part.endsWith("~~")) return <s key={index}>{markdown(part.slice(2, -2))}</s>;
    if ((part.startsWith("**") && part.endsWith("**")) || (part.startsWith("__") && part.endsWith("__"))) return <strong key={index}>{markdown(part.slice(2, -2))}</strong>;
    if ((part.startsWith("*") && part.endsWith("*")) || (part.startsWith("_") && part.endsWith("_"))) return <em key={index}>{markdown(part.slice(1, -1))}</em>;
    if (part.startsWith("`") && part.endsWith("`")) return <code key={index}>{part.slice(1, -1)}</code>;
    return part;
  });
}
function markdownBlocks(source: string): ReactNode[] {
  const lines = source.split("\n"), blocks: ReactNode[] = [];
  for (let index = 0; index < lines.length;) {
    const list = lines[index].match(/^(?:([-*]) |(\d+)\. )(.*)$/);
    if (list) {
      const ordered = Boolean(list[2]), items: ReactNode[] = [];
      while (index < lines.length) {
        const item = lines[index].match(/^(?:([-*]) |(\d+)\. )(.*)$/);
        if (!item || Boolean(item[2]) !== ordered) break;
        items.push(<li key={index}>{markdown(item[3])}</li>); index++;
      }
      blocks.push(ordered ? <ol key={index} start={Number(list[2])}>{items}</ol> : <ul key={index}>{items}</ul>);
    } else {
      const paragraph: string[] = [];
      while (index < lines.length && !/^(?:[-*] |\d+\. )/.test(lines[index])) { paragraph.push(lines[index]); index++; }
      blocks.push(<p key={index}>{markdown(paragraph.join("\n"))}</p>);
    }
  }
  return blocks;
}
export function WhatsAppFlowSheet({ compilation, screenId, prompt, options, screenData, busy, submit, onClose, resetKey }: Props) {
  const screens = parseFlowScreens(compilation);
  const [localScreen, setLocalScreen] = useState<string>();
  const [values, setValues] = useState<Record<string, string | string[] | boolean>>({});
  const [open, setOpen] = useState(true);
  const [validation, setValidation] = useState("");
  useEffect(() => { setValues({}); setLocalScreen(undefined); setValidation(""); setOpen(true); }, [screenId, prompt, resetKey]);
  const close = useCallback(() => { setOpen(false); onClose?.(); }, [onClose]);
  const screen = screens.find(item => item.id === (localScreen ?? screenId)) ?? screens[0];
  const flatten = (items: FlowComponent[]): FlowComponent[] => items.flatMap(item => item.type === "Form" ? flatten(item.children ?? []) : [item]);
  const components = flatten(screen?.layout.children ?? []);
  const data: Record<string, unknown> = {
    ...Object.fromEntries(Object.entries(screen?.data ?? {}).map(([key, field]) => [key, field.__example__])),
    error: "", has_error: false,
    ...(prompt !== undefined ? { prompt } : {}),
    ...(options !== undefined ? { options: options.map(option => ({ ...option, title: option.label })) } : {}),
    ...screenData,
  };
  const binding = (value: unknown): unknown => {
    const match = typeof value === "string" ? value.match(/^\$\{data\.([A-Za-z0-9_]+)\}$/) : null;
    return match ? data[match[1]] : value;
  };
  const resolve = (value: unknown) => text(binding(value));
  const visible = (component: FlowComponent) => component.visible === undefined || binding(component.visible) === true;
  const shown = components.filter(visible);
  const footer = shown.find(item => item.type === "Footer");
  const choiceSource = (component: FlowComponent): WhatsAppOption[] => {
    const source = binding(component["data-source"]);
    return Array.isArray(source) ? source.map((row: Record<string, unknown>) => ({ id: text(row.id), label: text(row.title) || text(row.label), description: text(row.description) || undefined })) : [];
  };
  const update = (name: string, value: string | string[] | boolean) => setValues(old => ({ ...old, [name]: value }));
  function render(component: FlowComponent, index: number) {
    if (!visible(component)) return null;
    const name = text(component.name) || `field-${index}`;
    const label = resolve(component.label);
    const value = values[name];
    const required = component.required === true;
    const common = { name, required, disabled: busy || component.enabled !== undefined && binding(component.enabled) !== true };
    switch (component.type) {
      case "TextHeading": return <h2 key={index}>{resolve(component.text)}</h2>;
      case "TextSubheading": return <h3 key={index}>{resolve(component.text)}</h3>;
      case "TextCaption": case "TextBody": {
        const body = resolve(component.text);
        const weight = text(component["font-weight"]);
        return body ? <div key={index} className={`wa-flow-text ${component.type === "TextCaption" ? "wa-flow-caption" : "wa-flow-copy"}`} style={{ fontWeight: weight.includes("bold") ? 700 : undefined, fontStyle: weight.includes("italic") ? "italic" : undefined, textDecoration: binding(component.strikethrough) === true ? "line-through" : undefined }} role={component.text === "${data.error}" ? "alert" : undefined}>{component.markdown === true ? markdownBlocks(body) : body}</div> : null;
      }
      case "TextInput": case "TextArea": case "DatePicker": return <label key={index}>{label}{required && " *"}{component.type === "TextArea" ? <textarea {...common} value={typeof value === "string" ? value : ""} onChange={e => update(name, e.target.value)}/> : <input {...common} type={component.type === "DatePicker" ? "date" : ["email", "number", "password"].includes(text(component["input-type"])) ? text(component["input-type"]) : component["input-type"] === "phone" ? "tel" : "text"} value={typeof value === "string" ? value : ""} onChange={e => update(name, e.target.value)}/>}</label>;
      case "Dropdown": return <label key={index}>{label}{required && " *"}<select {...common} value={typeof value === "string" ? value : ""} onChange={e => update(name, e.target.value)}><option value="">Select an option</option>{choiceSource(component).map(option => <option key={option.id} value={option.id}>{option.label}{option.description ? ` — ${option.description}` : ""}</option>)}</select></label>;
      case "RadioButtonsGroup": case "CheckboxGroup": return <fieldset key={index}><legend>{label}{required && " *"}</legend>{choiceSource(component).map(option => <label className="wa-flow-option" key={option.id}><span className="wa-flow-option-copy"><span>{option.label}</span>{option.description && <small>{option.description}</small>}</span><input name={name} disabled={common.disabled} type={component.type === "CheckboxGroup" ? "checkbox" : "radio"} required={component.type === "RadioButtonsGroup" && required} checked={Array.isArray(value) ? value.includes(option.id) : value === option.id} onChange={e => update(name, component.type === "CheckboxGroup" ? e.target.checked ? [...(Array.isArray(value) ? value : []), option.id] : (Array.isArray(value) ? value : []).filter(id => id !== option.id) : option.id)}/></label>)}</fieldset>;
      case "OptIn": return <label className="wa-flow-option" key={index}><span>{label}</span><input {...common} type="checkbox" checked={value === true} onChange={e => update(name, e.target.checked)}/></label>;
      case "EmbeddedLink": {
        const action = component["on-click-action"] as Record<string, unknown> | undefined;
        const next = action?.next as Record<string, unknown> | undefined;
        const target = typeof next?.name === "string" ? next.name : undefined;
        const url = action?.name === "open_url" ? previewURL(action.url) : undefined;
        if (url) return <a className="wa-action" key={index} href={url} target="_blank" rel="noopener noreferrer">{resolve(component.text) || label}</a>;
        return <button className="wa-action" key={index} type="button" disabled={busy || !target || !screens.some(item => item.id === target)} onClick={() => { setLocalScreen(target); setValues({}); }}>{resolve(component.text) || label}</button>;
      }
      case "Image": return <div key={index} className="wa-media" role="img" aria-label={text(component["alt-text"]) || "Flow image"}><ImageIcon size={36}/><small>{text(component["alt-text"]) || "Image preview"}</small></div>;
      case "Footer": return null;
      default: return <p className="wa-notice" key={index}>This Flow component is unavailable in preview.</p>;
    }
  }
  function advance(event: FormEvent) {
    event.preventDefault();
    const missingGroup = shown.find(component => component.type === "CheckboxGroup" && component.required === true && (!Array.isArray(values[text(component.name)]) || !(values[text(component.name)] as string[]).length));
    if (missingGroup) { setValidation(`Choose at least one option for ${resolve(missingGroup.label) || "the required field"}.`); return; }
    setValidation("");
    const action = footer?.["on-click-action"] as Record<string, unknown> | undefined;
    const next = action?.next as Record<string, unknown> | undefined;
    if (action?.name === "navigate" && typeof next?.name === "string" && screens.some(item => item.id === next.name)) { setLocalScreen(next.name); setValues({}); return; }
    if (action?.name === "complete") { close(); return; }
    const answer = values.answer ?? Object.values(values)[0];
    const id = Array.isArray(answer) ? answer.join(", ") : answer === undefined ? "" : String(answer);
    const option = shown.flatMap(choiceSource).find(item => item.id === id);
    submit(id, option?.label ?? id);
  }
  if (!open) return <div className="wa-flow-reopen"><button type="button" onClick={() => setOpen(true)}>Open Flow preview</button></div>;
  return <PreviewSheet title={screen?.title || "WhatsApp Flow"} full onClose={close}><form className="wa-flow-form" onSubmit={advance} data-testid="compiled-flow-screen" data-screen={screen?.id}><div className="wa-flow-body">{validation && <p className="wa-flow-validation" role="alert">{validation}</p>}{components.length ? components.map(render) : <><h2>{screen?.title || "Request received"}</h2><p>{prompt}</p>{options?.map(option => <button type="button" disabled={busy} key={option.id} onClick={() => submit(option.id, option.label)}>{option.label}</button>)}</>}</div>{footer && <div className="wa-flow-footer">{(resolve(footer["left-caption"]) || resolve(footer["center-caption"]) || resolve(footer["right-caption"])) && <div className="wa-flow-footer-captions"><span>{resolve(footer["left-caption"])}</span><span>{resolve(footer["center-caption"])}</span><span>{resolve(footer["right-caption"])}</span></div>}<button type="submit" disabled={busy || footer.enabled !== undefined && binding(footer.enabled) !== true}>{resolve(footer.label) || "Continue"}</button><small>WhatsApp Flow · preview only</small></div>}</form></PreviewSheet>;
}
