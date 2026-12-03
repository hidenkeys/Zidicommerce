import { useState } from "react";
import { Sparkles } from "lucide-react";
import { Badge, Button, Field, Input, Select, Textarea } from "../ui";
import { ZidiChat } from "../assistant/ZidiChat";
import { experienceModeLabel } from "../../lib/experience-modes";

type Connection = { id: string; display_name: string; status: string };
export const experiencePromptExamples: Record<string, string> = {
  automated_commerce: "Help customers browse our cakes, choose size and flavour, then collect pickup details and take payment.",
  guided_questions: "Ask what size and flavour of cake they want, their pickup date, then show matching cakes.",
  whatsapp_flow: "Create screens for cake size and flavour, pickup date, and contact details, then show a confirmation screen.",
  ai: "Answer questions about our cakes and delivery options, suggest matching products, and hand over to our team when needed.",
};
export function composeExperienceMessage(mode: string, prompt: string, keyword: string, connection: string) {
  return [
    "Draft a new experience for Flow Studio.",
    `Mode: ${mode} (${experienceModeLabel(mode)}).`,
    `Description: ${prompt.trim()}`,
    ...(keyword.trim() ? [`Entry keyword: ${keyword.trim()}`] : []),
    ...(connection ? [`Connection ID: ${connection}`] : []),
    "Please prepare an experience draft for me to review.",
  ].join("\n");
}
export function DescribeExperience({ mode, connections }: { mode: string; connections: Connection[] }) {
  const [prompt, setPrompt] = useState("");
  const [keyword, setKeyword] = useState("");
  const [connection, setConnection] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  return <section className="flow-new-form" aria-label="Describe an experience to Zidi">
    <Badge>{experienceModeLabel(mode)}</Badge>
    <p>Describe what customers should be able to do. Zidi creates a draft for you to review. Finish publishing, activation and binding in Flow Studio.</p>
    {!message ? <form className="flow-new-form" onSubmit={event => { event.preventDefault(); if (prompt.trim()) setMessage(composeExperienceMessage(mode, prompt, keyword, connection)); }}>
      <Field label="Describe your experience"><Textarea autoFocus rows={6} required value={prompt} placeholder={experiencePromptExamples[mode]} onChange={event => setPrompt(event.target.value)} /></Field>
      <Field label="Entry keyword (optional)"><Input value={keyword} maxLength={48} placeholder="order_cake" onChange={event => setKeyword(event.target.value)} /></Field>
      <Field label="Channel connection (optional)"><Select value={connection} onChange={event => setConnection(event.target.value)}><option value="">Choose later · unbound preview</option>{connections.filter(item => item.status !== "archived").map(item => <option key={item.id} value={item.id}>{item.display_name}</option>)}</Select></Field>
      <Button type="submit" variant="primary" icon={Sparkles} disabled={!prompt.trim()}>Draft with Zidi</Button>
    </form> : <ZidiChat key={mode} surface="flow_studio" page="/journeys/new" initialMessage={message} intro={`Let’s draft your ${experienceModeLabel(mode)} experience. Review the outline before creating a draft.`} suggestedPrompts={[]} onBusyChange={setBusy} />}
    {busy && <p role="status" aria-live="polite">Zidi is drafting your experience…</p>}
  </section>;
}
