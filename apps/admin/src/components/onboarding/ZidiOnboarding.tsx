import { catalogueCount } from "../../lib/account";
import { useState } from "react";
import { Link } from "react-router-dom";
import { Button, Card, Badge } from "../ui";
import { ZidiChat } from "../assistant/ZidiChat";
import { setupHref } from "../../lib/format";
import "./onboarding.css";

export function catalogueImportSummary(result: Record<string, unknown>) {
  return (["categories", "products", "variants"] as const).map(key => {
    const value = result[key] ?? result[`${key}_created`];
    const count = typeof value === "number" ? value : value && typeof value === "object" ? Object.keys(value).length : 0;
    return catalogueCount(count, key);
  }).join(" · ");
}

export function ZidiOnboarding({ catalogueComplete, canManageSetup, hasActiveStore = false, onApplied }: { catalogueComplete: boolean; canManageSetup: boolean; hasActiveStore?: boolean; onApplied: () => void }) {
  const [expanded, setExpanded] = useState(!catalogueComplete);
  const [result, setResult] = useState<Record<string, unknown> | null>(null);
  if (!canManageSetup || (catalogueComplete && !result)) return null;
  return <Card className={`zidi-onboarding${result ? " is-complete" : ""}`} data-tour-region="zidi-onboarding">
    <header className="zidi-onboarding-head">
      <div><span className="section-kicker">Your catalogue, with Zidi</span><h2>{result ? "Your catalogue is ready" : "Build your catalogue with Zidi"}</h2><p>{result ? catalogueImportSummary(result) : "Start with what you sell. Review every product and price before adding it."}</p></div>
      {result ? <Badge tone="success">Catalogue updated</Badge> : <Button type="button" variant="ghost" aria-expanded={expanded} aria-controls="zidi-onboarding-chat" onClick={() => setExpanded(value => !value)}>{expanded ? "Collapse" : "Open Zidi"}</Button>}
    </header>
    {result ? <div className="zidi-onboarding-success" role="status"><p>Catalogue changes applied. {hasActiveStore ? "Set stock levels for your store next." : "Add a store before setting stock levels."}</p><Link className="button primary" to={setupHref(hasActiveStore ? "inventory" : "stores")}>{hasActiveStore ? "Next: set inventory" : "Next: add a store"}</Link></div> : <>
      <div id="zidi-onboarding-chat" hidden={!expanded}><ZidiChat surface="onboarding" page="setup/catalogue" intro="Hi, I'm Zidi. Tell me what you sell, paste your menu or price list, or upload a PDF, photo or spreadsheet, and I'll draft your catalogue for you to check." suggestedPrompts={["Upload my menu", "Add Jollof Rice ₦3,500 and Chapman ₦2,000", "What can you read?"]} onApplied={applied => { setResult(applied); setExpanded(false); onApplied(); }} /></div>
      <footer className="zidi-onboarding-footer"><Link to={setupHref("catalogue")}>Add products manually</Link><small>Products can be added before you create a store. Inventory needs a store.</small></footer>
    </>}
  </Card>;
}
