import { catalogueCount } from "../../lib/account";
import { useEffect, useState } from "react";
import { AlertTriangle, Trash2 } from "lucide-react";
import { Badge, Button, ErrorState, Field, Input, Modal, Select } from "../ui";
import { assistantApi, type CataloguePayload, type CatalogueProposal } from "./api";
import "./assistant.css";

export function currencyFactor(currency: string) {
  try { return 10 ** (new Intl.NumberFormat("en", { style: "currency", currency }).resolvedOptions().maximumFractionDigits ?? 2); }
  catch { return 100; }
}

export function CatalogueDraftReview({ proposal, canWrite = true, canApply = true, onApplied }: { proposal: CatalogueProposal; canWrite?: boolean; canApply?: boolean; onApplied?: (result: Record<string, unknown>) => void }) {
  const [current, setCurrent] = useState(proposal);
  const [payload, setPayload] = useState<CataloguePayload>(() => structuredClone(proposal.payload));
  const [onlyCheck, setOnlyCheck] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [clock, setClock] = useState(Date.now());
  useEffect(() => { const timer = window.setInterval(() => setClock(Date.now()), 1000); return () => window.clearInterval(timer); }, []);
  const expired = current.status === "expired" || (current.status === "pending" && new Date(current.expires_at).getTime() <= clock);
  const disabled = busy || !canWrite || current.status !== "pending" || expired;
  const lowCount = payload.products.filter(product => product.confidence === "low").length;
  const valid = payload.products.length > 0 && payload.products.every(product => product.name.trim() && product.variants.length > 0 && product.variants.every(variant => variant.name.trim() && Number.isSafeInteger(variant.price_minor) && variant.price_minor >= 0));
  function editProduct(index: number, update: Partial<CataloguePayload["products"][number]>) {
    setPayload(previous => {
      const product = previous.products[index];
      return { ...previous,
        products: previous.products.map((entry, i) => i === index ? { ...entry, ...update } : entry),
        inventory: previous.inventory?.map(entry => {
          if (entry.product_key !== product.key || !update.variants) return entry;
          const variantIndex = product.variants.findIndex(variant => variant.name === entry.variant_name);
          return variantIndex < 0 ? entry : { ...entry, variant_name: update.variants[variantIndex].name };
        }),
      };
    });
  }
  async function apply() {
    if (disabled || conflict || !canApply || !valid) return;
    setBusy(true); setError("");
    try { const response = await assistantApi.applyProposal(current.id, payload); if (response.proposal.kind === "catalogue_import") setCurrent({ ...response.proposal, result: response.result }); setConfirm(false); onApplied?.(response.result); }
    catch (reason) { setConflict((reason as { status?: number }).status === 409); setError((reason as { status?: number }).status === 409 ? "Values changed since this draft was created. Ask Zidi for a fresh draft." : reason instanceof Error ? reason.message : "Could not apply this draft. Please try again."); setConfirm(false); }
    finally { setBusy(false); }
  }
  async function discard() {
    if (disabled) return;
    setBusy(true); setError("");
    try { const rejected = await assistantApi.rejectProposal(current.id); if (rejected.kind === "catalogue_import") setCurrent(rejected); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "Could not discard this draft. Please try again."); }
    finally { setBusy(false); }
  }
  const groups = [...payload.categories, ...(payload.products.some(product => !payload.categories.some(category => category.key === product.category_key)) ? [{ key: "", name: "Uncategorised" }] : [])];
  return <section className="zidi-draft" aria-label="Catalogue draft review">
    <header><h3>Review catalogue draft</h3><p>{current.summary}</p><p className="zidi-assistant-muted">{catalogueCount(payload.products.length, "products")} · {catalogueCount(payload.categories.length, "categories")} · {catalogueCount(payload.products.reduce((count, product) => count + product.variants.length, 0), "variants")}</p></header>
    {current.status === "applied" ? <div className="zidi-assistant-notice" role="status"><strong>Catalogue updated</strong>{(["categories", "products", "variants"] as const).map(key => { const value = (current.result ?? {})[key]; const count = typeof value === "number" ? value : value && typeof value === "object" ? Object.keys(value).length : null; return count === null ? null : <p key={key}>{catalogueCount(count, key)} added or updated</p>; })}</div> : current.status === "rejected" ? <p role="status">Draft discarded. Your catalogue was not changed.</p> : expired ? <p role="status">This draft has expired. Ask Zidi for a new draft.</p> : <p className="zidi-assistant-muted">Check names and prices before applying. Nothing changes until you confirm.</p>}
    <label className="zidi-draft-filter"><input type="checkbox" checked={onlyCheck} onChange={event => setOnlyCheck(event.target.checked)} />Show only items to check ({lowCount})</label>
    {onlyCheck && lowCount === 0 ? <p>No items need checking.</p> : null}
    <fieldset className="zidi-draft-fields" disabled={disabled}>
      {groups.map(category => {
        const products = payload.products.map((product, index) => ({ product, index })).filter(({ product }) => (category.key ? product.category_key === category.key : !payload.categories.some(entry => entry.key === product.category_key)) && (!onlyCheck || product.confidence === "low"));
        return products.length ? <section className="zidi-draft-category" key={category.key}><h4>{category.name}</h4>{products.map(({ product, index }) => <div className={`zidi-draft-product${product.confidence === "low" ? " zidi-draft-product--check" : ""}`} key={product.key}>
          {product.confidence === "low" ? <div className="zidi-draft-warning"><AlertTriangle size={16} aria-hidden="true" /><Badge tone="warning">Needs checking</Badge>{product.note ? <span>{product.note}</span> : null}</div> : null}
          <div className="zidi-draft-grid"><Field label="Product name"><Input value={product.name} onChange={event => editProduct(index, { name: event.target.value })} required /></Field><Field label="Category"><Select value={product.category_key} onChange={event => editProduct(index, { category_key: event.target.value })}><option value="">Uncategorised</option>{payload.categories.map(entry => <option key={entry.key} value={entry.key}>{entry.name}</option>)}</Select></Field></div>
          {product.variants.map((variant, variantIndex) => <div className="zidi-draft-grid" key={variantIndex}><Field label="Variant name"><Input value={variant.name} onChange={event => editProduct(index, { variants: product.variants.map((entry, i) => i === variantIndex ? { ...entry, name: event.target.value } : entry) })} required /></Field><Field label={`Price (${variant.currency || payload.currency})`}><Input type="number" min="0" step={1 / currencyFactor(variant.currency || payload.currency)} value={Number.isFinite(variant.price_minor) ? variant.price_minor / currencyFactor(variant.currency || payload.currency) : ""} onChange={event => editProduct(index, { variants: product.variants.map((entry, i) => i === variantIndex ? { ...entry, price_minor: event.target.value === "" ? NaN : Math.round(Number(event.target.value) * currencyFactor(entry.currency || payload.currency)) } : entry) })} required /></Field></div>)}
          <Button type="button" size="sm" variant="ghost" icon={Trash2} onClick={() => setPayload(previous => ({ ...previous, products: previous.products.filter((_, i) => i !== index), inventory: previous.inventory?.filter(entry => entry.product_key !== product.key) }))}>Remove product</Button>
        </div>)}</section> : null;
      })}
    </fieldset>
    {error ? <ErrorState title="Draft could not be updated" body={error} /> : null}
    {canWrite && !canApply && current.status === "pending" && <p className="zidi-assistant-notice" role="note">An organization administrator must apply catalogue changes. Share this draft with them.</p>}
    {current.status === "pending" && !expired && <div className="zidi-draft-actions"><Button type="button" variant="primary" disabled={disabled || conflict || !canApply || !valid} onClick={() => setConfirm(true)}>Apply catalogue</Button><Button type="button" disabled={disabled} loading={busy} onClick={() => void discard()}>Discard</Button></div>}
    {!valid && current.status === "pending" ? <p className="zidi-assistant-muted">Add at least one product, with names and valid prices for every variant.</p> : null}
    <Modal open={confirm} title="Apply catalogue draft?" description={`Add ${catalogueCount(payload.products.length, "products")} to your catalogue with the names and prices shown in this draft.`} onClose={() => !busy && setConfirm(false)} footer={<><Button type="button" disabled={busy} onClick={() => setConfirm(false)}>Cancel</Button><Button type="button" variant="primary" disabled={disabled || conflict || !canApply || !valid} loading={busy} onClick={() => void apply()}>Confirm apply</Button></>} />
  </section>;
}
