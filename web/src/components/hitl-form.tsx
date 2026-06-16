"use client";

import { useState, useCallback } from "react";
import { Button } from "@/components/ui/button";
import { type HITLRequest, type HITLSchema, type HITLFieldSpec } from "@/lib/api";
import { Send } from "lucide-react";

interface Props {
  request: HITLRequest;
  agentId: string;
  onSubmit: (requestId: string, response: Record<string, unknown>) => Promise<void>;
}

function parseSchema(raw: string): HITLSchema | null {
  if (!raw) return null;
  try {
    return JSON.parse(raw) as HITLSchema;
  } catch {
    return null;
  }
}

/** Renders the HITL form inline in the chat, replacing the normal composer
 *  while the agent is waiting for human input.
 *
 *  Two modes:
 *   - Schema present: renders each field (text, textarea, select, checkbox).
 *   - No schema: renders a single free-text textarea.
 *
 *  On submit, calls onSubmit(requestId, responseObject) which POSTs to the
 *  backend and unblocks the waiting tool.
 */
export function HITLForm({ request, agentId, onSubmit }: Props) {
  const schema = parseSchema(request.schema);
  const fields: HITLFieldSpec[] = schema?.fields ?? [];

  // Use a flat string map for form values. Checkbox uses "true"/"false".
  const [values, setValues] = useState<Record<string, string>>(() => {
    const init: Record<string, string> = {};
    for (const f of fields) {
      init[f.name] = f.defaultValue ?? (f.type === "checkbox" ? "false" : "");
    }
    return init;
  });
  const [freeText, setFreeText] = useState("");
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = useCallback(async () => {
    if (submitting) return;
    setSubmitting(true);
    try {
      let response: Record<string, unknown>;
      if (fields.length > 0) {
        // Convert "true"/"false" strings for checkboxes.
        response = Object.fromEntries(
          fields.map((f) => [f.name, f.type === "checkbox" ? values[f.name] === "true" : values[f.name]])
        );
      } else {
        // Free text: wrap in a standard {response: ...} envelope.
        response = { response: freeText };
      }
      await onSubmit(request.id, response);
    } finally {
      setSubmitting(false);
    }
  }, [submitting, fields, values, freeText, request.id, onSubmit]);

  const canSubmit = fields.length > 0
    ? fields.filter((f) => f.required).every((f) => values[f.name]?.trim())
    : freeText.trim().length > 0;

  return (
    <div className="shrink-0 px-4 pb-6 pt-2">
      <div className="mx-auto max-w-2xl">
        {/* Header */}
        <div className="mb-3 rounded-xl border border-amber-500/30 bg-amber-500/8 px-4 py-3">
          <p className="text-xs font-medium uppercase tracking-wider text-amber-600 dark:text-amber-400 mb-1.5">
            Agent is waiting for your input
          </p>
          <p className="text-sm text-foreground leading-snug whitespace-pre-wrap">{request.prompt}</p>
        </div>

        {/* Form fields */}
        <div className="rounded-xl border border-border bg-card px-4 py-3 space-y-3">
          {fields.length === 0 ? (
            // Free text
            <textarea
              value={freeText}
              onChange={(e) => setFreeText(e.target.value)}
              placeholder="Type your response…"
              rows={3}
              className="block w-full resize-none rounded-lg border border-border bg-background px-3 py-2 text-sm placeholder:text-muted-foreground/50 outline-none focus:ring-2 focus:ring-ring/20"
              style={{ maxHeight: 200, minHeight: 72 }}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  if (canSubmit) handleSubmit();
                }
              }}
              autoFocus
            />
          ) : (
            fields.map((field) => (
              <div key={field.name} className="space-y-1">
                <label className="block text-xs font-medium text-foreground">
                  {field.label}
                  {field.required && <span className="ml-0.5 text-destructive">*</span>}
                </label>
                {field.type === "textarea" ? (
                  <textarea
                    value={values[field.name] ?? ""}
                    onChange={(e) => setValues((v) => ({ ...v, [field.name]: e.target.value }))}
                    placeholder={field.placeholder}
                    rows={3}
                    className="block w-full resize-none rounded-lg border border-border bg-background px-3 py-2 text-sm placeholder:text-muted-foreground/50 outline-none focus:ring-2 focus:ring-ring/20"
                  />
                ) : field.type === "select" ? (
                  <select
                    value={values[field.name] ?? ""}
                    onChange={(e) => setValues((v) => ({ ...v, [field.name]: e.target.value }))}
                    className="block w-full rounded-lg border border-border bg-background px-3 py-2 text-sm outline-none focus:ring-2 focus:ring-ring/20"
                  >
                    <option value="">— choose —</option>
                    {(field.options ?? []).map((opt) => (
                      <option key={opt} value={opt}>{opt}</option>
                    ))}
                  </select>
                ) : field.type === "checkbox" ? (
                  <label className="flex items-center gap-2 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={values[field.name] === "true"}
                      onChange={(e) => setValues((v) => ({ ...v, [field.name]: e.target.checked ? "true" : "false" }))}
                      className="h-4 w-4 rounded border-border"
                    />
                    <span className="text-sm text-muted-foreground">{field.placeholder ?? field.label}</span>
                  </label>
                ) : (
                  // text (default)
                  <input
                    type="text"
                    value={values[field.name] ?? ""}
                    onChange={(e) => setValues((v) => ({ ...v, [field.name]: e.target.value }))}
                    placeholder={field.placeholder}
                    className="block w-full rounded-lg border border-border bg-background px-3 py-2 text-sm placeholder:text-muted-foreground/50 outline-none focus:ring-2 focus:ring-ring/20"
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !e.nativeEvent.isComposing && canSubmit) {
                        e.preventDefault();
                        handleSubmit();
                      }
                    }}
                  />
                )}
              </div>
            ))
          )}

          {/* Submit */}
          <div className="flex justify-end pt-1">
            <Button
              onClick={handleSubmit}
              disabled={!canSubmit || submitting}
              size="sm"
              className="gap-1.5"
            >
              <Send className="h-3.5 w-3.5" />
              {submitting ? "Submitting…" : "Submit"}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
