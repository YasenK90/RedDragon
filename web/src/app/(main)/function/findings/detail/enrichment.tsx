"use client";

import * as React from "react";

import { Loader2Icon, SparklesIcon, Trash2Icon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";
import type { Finding, FindingEnrichment, FindingEvidence, Reproduction } from "@/lib/types";

// Analysis tab (RedDragon Phase 2B/2C): the AI/human enrichment overlay, the
// worker's verbatim structured reproduction, and the per-step evidence
// screenshots. The finding's own fields are never edited here — this is the
// management/report layer on top.

function VerbatimBlock({ label, text }: { label: string; text: string }) {
  const [copied, setCopied] = React.useState(false);
  return (
    <div className="grid gap-1">
      <div className="flex items-center justify-between">
        <span className="text-muted-foreground text-xs">{label}</span>
        <button
          className="text-muted-foreground hover:text-foreground text-xs"
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(text);
              setCopied(true);
              setTimeout(() => setCopied(false), 1200);
            } catch {
              /* clipboard unavailable */
            }
          }}
        >
          {copied ? "copied" : "copy"}
        </button>
      </div>
      <pre className="max-h-72 overflow-auto rounded-md border bg-muted/40 p-2 font-mono text-xs whitespace-pre-wrap">
        {text}
      </pre>
    </div>
  );
}

// EvidenceStrip uploads / lists / deletes the screenshots attached to one
// reproduction step (or the overview when stepIndex is 0).
function EvidenceStrip({ findingId, stepIndex }: { findingId: string; stepIndex: number }) {
  const [items, setItems] = React.useState<{ evidence: FindingEvidence; url: string }[]>([]);
  const [uploading, setUploading] = React.useState(false);

  const load = React.useCallback(() => {
    api
      .findingEvidence(findingId)
      .then((r) => setItems(r.items.filter((x) => x.evidence.step_index === stepIndex)))
      .catch(() => setItems([]));
  }, [findingId, stepIndex]);
  React.useEffect(load, [load]);

  async function upload(file: File) {
    setUploading(true);
    try {
      await api.uploadFindingEvidence(findingId, file, { step_index: stepIndex });
      load();
    } catch (e) {
      toast.error("Upload failed: " + (e as Error).message);
    } finally {
      setUploading(false);
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-2">
      {items.map((x) => (
        <div key={x.evidence.id} className="group relative">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src={x.url}
            alt={x.evidence.caption || `evidence ${x.evidence.id}`}
            className="h-16 w-24 rounded border object-cover"
          />
          <button
            className="absolute -top-1.5 -right-1.5 hidden rounded-full bg-destructive p-0.5 text-white group-hover:block"
            title={x.evidence.caption || "delete"}
            onClick={() =>
              api
                .deleteFindingEvidence(findingId, x.evidence.id)
                .then(load)
                .catch((e) => toast.error((e as Error).message))
            }
          >
            <Trash2Icon className="size-3" />
          </button>
        </div>
      ))}
      <label className="flex h-16 w-24 cursor-pointer items-center justify-center rounded-md border border-dashed text-muted-foreground hover:text-foreground">
        <input
          type="file"
          accept=".png,.jpg,.jpeg,.gif"
          className="hidden"
          onChange={(e) => e.target.files?.[0] && upload(e.target.files[0])}
          disabled={uploading}
        />
        {uploading ? <Loader2Icon className="size-4 animate-spin" /> : <UploadIcon className="size-4" />}
      </label>
    </div>
  );
}

export function FindingAnalysisTab({ finding }: { finding: Finding }) {
  const id = finding.id;
  const [enrichment, setEnrichment] = React.useState<FindingEnrichment | null>(null);
  const [jobStatus, setJobStatus] = React.useState<string>("idle");
  const [editing, setEditing] = React.useState(false);
  const [draft, setDraft] = React.useState<{ name: string; target: string }>({ name: "", target: "" });

  // The detail response already carries the structured reproduction.
  const repro: Reproduction | null = finding.reproduction ?? null;

  const loadEnrichment = React.useCallback(() => {
    api
      .findingEnrichment(id)
      .then((r) => setEnrichment(r.enrichment))
      .catch(() => setEnrichment(null));
  }, [id]);
  React.useEffect(loadEnrichment, [loadEnrichment]);

  // Poll while an AI-analysis run is in flight; when it lands, refresh.
  React.useEffect(() => {
    if (jobStatus !== "analyzing") return;
    const t = setInterval(async () => {
      try {
        const s = await api.enrichFindingStatus(id);
        if (s.status !== "analyzing") {
          setJobStatus(s.status);
          if (s.status === "done") {
            setEnrichment(s.enrichment ?? null);
            toast.success("AI analysis complete");
          }
          if (s.status === "failed") toast.error("AI analysis failed: " + (s.error ?? "unknown"));
        }
      } catch {
        /* transient poll errors are non-fatal */
      }
    }, 2000);
    return () => clearInterval(t);
  }, [id, jobStatus]);

  async function runAnalysis() {
    if (jobStatus === "analyzing") return;
    try {
      const snap = await api.enrichFinding(id);
      setJobStatus(snap.status);
      if (snap.status === "analyzing") toast.info("AI analysis started");
    } catch (e) {
      toast.error("Failed to start analysis: " + (e as Error).message);
    }
  }

  async function saveEdit() {
    try {
      const r = await api.patchFindingEnrichment(id, draft);
      setEnrichment(r.enrichment);
      setEditing(false);
      toast.success("Enrichment updated");
    } catch (e) {
      toast.error("Save failed: " + (e as Error).message);
    }
  }

  const steps = repro?.steps ?? [];

  return (
    <div className="flex flex-col gap-4">
      {/* Enrichment overlay */}
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="flex items-center gap-2 text-sm">
            <SparklesIcon className="size-4" /> AI enrichment
            {enrichment?.source && <Badge variant="outline">{enrichment.source}</Badge>}
            {enrichment?.severity && <Badge variant="outline">severity override: {enrichment.severity}</Badge>}
          </CardTitle>
          <div className="flex gap-2">
            {enrichment && (
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setDraft({ name: enrichment.name ?? "", target: enrichment.target ?? "" });
                  setEditing(true);
                }}
              >
                Edit
              </Button>
            )}
            <Button size="sm" onClick={runAnalysis} disabled={jobStatus === "analyzing"}>
              {jobStatus === "analyzing" ? <Loader2Icon className="animate-spin" /> : <SparklesIcon />}
              {jobStatus === "analyzing" ? "Analyzing…" : enrichment ? "Re-run analysis" : "Run AI analysis"}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="grid gap-3">
          {editing && (
            <div className="grid gap-2 rounded-md border p-3">
              <div className="grid gap-1.5">
                <Label className="text-xs">Name</Label>
                <Input value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
              </div>
              <div className="grid gap-1.5">
                <Label className="text-xs">Target</Label>
                <Input value={draft.target} onChange={(e) => setDraft({ ...draft, target: e.target.value })} />
              </div>
              <div className="flex gap-2">
                <Button size="sm" onClick={saveEdit}>
                  Save
                </Button>
                <Button size="sm" variant="outline" onClick={() => setEditing(false)}>
                  Cancel
                </Button>
              </div>
            </div>
          )}
          {!enrichment && jobStatus !== "analyzing" && (
            <p className="text-muted-foreground text-sm">
              No enrichment yet. Run the AI analysis to produce the structured report prose (description, risk,
              remediation, CVSS) from this finding&apos;s own recorded evidence — or confirm the finding and analysis
              starts automatically.
            </p>
          )}
          {enrichment && (
            <>
              <div className="grid gap-1 text-sm">
                <span className="font-medium">{enrichment.name || finding.name || finding.vulnclass}</span>
                {enrichment.target && <span className="text-muted-foreground text-xs">{enrichment.target}</span>}
                {enrichment.module && (
                  <span className="text-muted-foreground text-xs">module: {enrichment.module}</span>
                )}
                {enrichment.cvss_score !== undefined && enrichment.cvss_score > 0 && (
                  <span className="text-xs">
                    CVSS <span className="font-mono">{enrichment.cvss_score.toFixed(1)}</span>
                    {enrichment.cvss_vector && (
                      <span className="ml-2 font-mono text-muted-foreground">{enrichment.cvss_vector}</span>
                    )}
                  </span>
                )}
              </div>
              {(enrichment.description ?? []).map((p, i) => (
                <p key={i} className="text-sm">
                  {p}
                </p>
              ))}
              {(enrichment.risk_analysis ?? []).length > 0 && (
                <div className="grid gap-1">
                  <span className="text-muted-foreground text-xs font-medium">Risk analysis</span>
                  <ul className="ml-4 list-disc text-sm">
                    {(enrichment.risk_analysis ?? []).map((p, i) => (
                      <li key={i}>{p}</li>
                    ))}
                  </ul>
                </div>
              )}
              {(enrichment.remediation ?? []).length > 0 && (
                <div className="grid gap-1">
                  <span className="text-muted-foreground text-xs font-medium">Remediation</span>
                  <ul className="ml-4 list-decimal text-sm">
                    {(enrichment.remediation ?? []).map((p, i) => (
                      <li key={i}>{p}</li>
                    ))}
                  </ul>
                </div>
              )}
            </>
          )}
          <p className="text-muted-foreground text-xs">
            Enrichment never changes the finding&apos;s verification status — that stays under your control on the
            Overview tab.
          </p>
        </CardContent>
      </Card>

      {/* Structured reproduction (verbatim, worker-recorded) */}
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">Reproduction (verbatim, recorded during testing)</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3">
          {!repro && (
            <p className="text-muted-foreground text-sm">
              No structured reproduction recorded. Workers capture one via the report_finding tool&apos;s reproduction
              field; the report&apos;s test-process section then renders these steps verbatim — nothing is
              AI-reconstructed.
            </p>
          )}
          {repro && (
            <>
              {repro.entry_point && (
                <p className="text-sm">
                  Entry point: <span className="font-mono text-xs">{repro.entry_point}</span>
                </p>
              )}
              {(repro.prerequisites ?? []).length > 0 && (
                <div className="grid gap-1">
                  <span className="text-muted-foreground text-xs font-medium">Prerequisites</span>
                  <ul className="ml-4 list-disc text-sm">
                    {(repro.prerequisites ?? []).map((p, i) => (
                      <li key={i}>{p}</li>
                    ))}
                  </ul>
                </div>
              )}
              {repro.provenance && <p className="text-muted-foreground text-xs">Origin: {repro.provenance}</p>}
              {steps.map((st, i) => (
                <div key={i} className="grid gap-2 rounded-md border p-3">
                  <div className="flex items-center justify-between">
                    <span className="text-sm font-medium">Step {i + 1}</span>
                    <EvidenceStrip findingId={id} stepIndex={i + 1} />
                  </div>
                  {(st.expected || st.proves) && (
                    <p className="text-xs text-muted-foreground">
                      {st.expected && <>expected: {st.expected} </>}
                      {st.proves && <>· proves: {st.proves}</>}
                    </p>
                  )}
                  {st.request && <VerbatimBlock label="Request" text={st.request} />}
                  {st.response && <VerbatimBlock label="Response" text={st.response} />}
                </div>
              ))}
              {/* Overview evidence (step 0) + any unassigned shots */}
              <div className="grid gap-1">
                <span className="text-muted-foreground text-xs font-medium">Overview evidence</span>
                <EvidenceStrip findingId={id} stepIndex={0} />
              </div>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
