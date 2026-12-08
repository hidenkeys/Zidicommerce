import { fireEvent, render, screen, cleanup } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WhatsAppFlowSheet } from "./WhatsAppFlowSheet";

afterEach(cleanup);
const question = {
  id: "QUESTION", title: "Request",
  data: { has_error: { type: "boolean", __example__: false } },
  layout: { children: [
    { type: "TextSubheading", text: "Choose an item" },
    { type: "TextBody", text: "${data.error}", visible: "${data.has_error}", "font-weight": "bold" },
    { type: "RadioButtonsGroup", name: "answer", label: "Item", required: true, "data-source": "${data.options}" },
    { type: "Footer", label: "Submit", "on-click-action": { name: "data_exchange", payload: { answer: "${form.answer}", turn: "${data.turn}" } } },
  ] },
};
const options = [{ id: "sku-synthetic-1", title: "Cotton shirt", description: "NGN 12,000" }];

describe("WhatsApp Flow preview interactions", () => {
  it("submits the selected runtime ID and label, preserving catalogue descriptions", () => {
    const submit = vi.fn();
    render(<WhatsAppFlowSheet compilation={{ screens: [question] }} screenData={{ options, has_error: false }} busy={false} submit={submit}/>);
    fireEvent.click(screen.getByRole("radio", { name: "Cotton shirt NGN 12,000" }));
    fireEvent.click(screen.getByRole("button", { name: "Submit" }));
    expect(submit).toHaveBeenCalledWith("sku-synthetic-1", "Cotton shirt");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("updates boolean-bound errors from endpoint screen data without clearing the answer", () => {
    const props = { compilation: { screens: [question] }, busy: false, submit: vi.fn() };
    const { rerender } = render(<WhatsAppFlowSheet {...props} screenData={{ options, has_error: false, error: "Hidden" }}/>);
    const radio = screen.getByRole("radio", { name: "Cotton shirt NGN 12,000" });
    fireEvent.click(radio);
    rerender(<WhatsAppFlowSheet {...props} screenData={{ options, has_error: true, error: "This item is unavailable." }}/>);
    expect(screen.getByRole("alert")).toHaveTextContent("This item is unavailable.");
    expect(radio).toBeChecked();
    rerender(<WhatsAppFlowSheet {...props} screenData={{ options, has_error: false, error: "Hidden again" }}/>);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("completes the confirmation locally and never submits another runtime answer", () => {
    const submit = vi.fn(), onClose = vi.fn();
    const finish = { id: "FINISH", title: "Complete", layout: { children: [{ type: "TextHeading", text: "Request received" }, { type: "TextBody", text: "${data.prompt}" }, { type: "TextCaption", text: "We'll message you in this chat" }, { type: "Footer", label: "Done", "on-click-action": { name: "complete", payload: {} } }] } };
    render(<WhatsAppFlowSheet compilation={{ screens: [finish] }} screenData={{ prompt: "Order SYNTHETIC-42 received" }} busy={false} submit={submit} onClose={onClose}/>);
    expect(screen.getByRole("heading", { name: "Request received" })).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(submit).not.toHaveBeenCalled();
    expect(onClose).toHaveBeenCalledOnce();
    expect(screen.getByRole("button", { name: "Open Flow preview" })).toBeVisible();
  });
});
