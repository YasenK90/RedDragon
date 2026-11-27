"use client";

import * as React from "react";

import { CheckIcon, CopyIcon, DownloadIcon, FileTextIcon, Loader2Icon } from "lucide-react";
import { toast } from "sonner";

import { Markdown } from "@/components/markdown";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ReportJob, ReportTemplate } from "@/lib/types";
import { copyText } from "@/lib/utils";

// DeliverableReportCard drives the async deliverable pipeline (DOCX / Markdown
// zip): locale + optional named template + optional include-untriaged, then
// poll status until done and offer the download.
function DeliverableReportCard({ taskId }: { taskId: string }) {
  const [format, setFormat] = React.useState<"docx" | "md">("docx");
  const [locale, setLocale] = React.useState("zh-CN");
  const [templateId, setTemplateId] = React.useState("");
  const [templates, setTemplates] = React.useState<ReportTemplate[]>([]);
  const [all, setAll] = React.useState(false);
  const [job, setJob] = React.useState<ReportJob | null>(null);
  const [starting, setStarting] = React.useState(false);

  React.useEffect(() => {
    api
      .reportTemplates()
      .then(setTemplates)
      .catch(() => {});
  }, []);

  // Poll while a job is running; stop when it reaches a terminal state.
  React.useEffect(() => {
    if (!job || job.status !== "generating") return;
    const t = setInterval(async () => {
      try {
        const s = await api.reportStatus(taskId);
        setJob(s);
        if (s.status === "done") toast.success(`Report generated: ${s.filename ?? "report"}`);
        if (s.status === "failed") toast.error(`Report generation failed: ${s.error ?? "unknown"}`);
      } catch {
        /* transient poll errors are non-fatal */
      }
    }, 2000);
    return () => clearInterval(t);
  }, [job, taskId]);

  async function generate() {
    if (starting || job?.status === "generating") return;
    setStarting(true);
    try {
      const snap = await api.generateReport(taskId, {
        format,
        locale,
        template_id: templateId || undefined,
        all,
      });
      setJob(snap);
      if (snap.status === "generating") toast.info("Report generation started");
    } catch (e) {
      toast.error("Failed to start generation: " + (e as Error).message);
    } finally {
      setStarting(false);
    }
  }

  async function download() {
    try {
      await api.downloadReport(taskId);
    } catch (e) {
      toast.error("Download failed: " + (e as Error).message);
    }
  }

  return (
    <Card>
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle className="flex items-center gap-2 text-sm">
          <FileTextIcon className="size-4" /> Deliverable report (DOCX / Markdown)
        </CardTitle>
        {job?.status === "done" && (
          <Button size="sm" onClick={download}>
            <DownloadIcon /> Download {format === "md" ? "(.zip)" : "(.docx)"}
          </Button>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="flex flex-wrap items-end gap-3">
          <div className="grid gap-1.5">
            <Label className="text-xs">Format</Label>
            <Select value={format} onValueChange={(v) => setFormat(v as "docx" | "md")}>
              <SelectTrigger className="h-8 w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="docx">Word document (.docx)</SelectItem>
                <SelectItem value="md">Markdown bundle (.zip)</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label className="text-xs">Language</Label>
            <Select value={locale} onValueChange={setLocale}>
              <SelectTrigger className="h-8 w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="zh-CN">简体中文 (zh-CN)</SelectItem>
                <SelectItem value="zh-TW">繁體中文 (zh-TW)</SelectItem>
                <SelectItem value="en-US">English (en-US)</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label className="text-xs">Template</Label>
            <Select value={templateId} onValueChange={setTemplateId}>
              <SelectTrigger className="h-8 w-52">
                <SelectValue placeholder="None (report settings)" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">None (report settings)</SelectItem>
                {templates.map((t) => (
                  <SelectItem key={t.id} value={String(t.id)}>
                    {t.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <label className="flex items-center gap-2 pb-1.5 text-sm text-muted-foreground">
            <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> include untriaged
            findings
          </label>
          <Button size="sm" onClick={generate} disabled={starting || job?.status === "generating"}>
            {job?.status === "generating" || starting ? <Loader2Icon className="animate-spin" /> : <FileTextIcon />}
            {job?.status === "generating" ? "Generating…" : "Generate"}
          </Button>
        </div>
        {job?.status === "failed" && <p className="text-destructive text-sm">{job.error}</p>}
        <p className="text-muted-foreground text-xs">
          Deliverables include only triaged findings (confirmed / resolved / fixed / risk-accepted). Reproduction steps
          come verbatim from what the agents recorded; AI-written prose is grounded in the finding&apos;s own evidence
          and never fabricates requests or responses. Configure cover metadata (issuer, logo, personnel, CVSS) in System
          → Reports.
        </p>
      </CardContent>
    </Card>
  );
}

export function ReportTab({ taskId }: { taskId: string }) {
  const [report, setReport] = React.useState<string>("");
  const [loading, setLoading] = React.useState(true);
  const [copied, setCopied] = React.useState(false);

  React.useEffect(() => {
    let active = true;
    setLoading(true);
    api
      .report(taskId)
      .then((text) => {
        if (active) setReport(text);
      })
      .catch(() => {
        if (active) setReport("");
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [taskId]);

  async function copy() {
    if (!report) return;
    const ok = await copyText(report);
    if (ok) {
      setCopied(true);
      toast.success(t("Markdown copied"));
      setTimeout(() => setCopied(false), 1500);
    } else {
      toast.error(t("Copy failed; please select the text and copy it manually"));
    }
  }

  let content: React.ReactNode;
  if (loading) {
    content = (
      <div className="flex flex-col items-center justify-center gap-2 rounded-md border border-dashed py-16 text-muted-foreground text-sm">
        <FileTextIcon className="size-8 opacity-40" />
        {t("Loading…")}
      </div>
    );
  } else if (report) {
    content = (
      <div className="max-h-[60vh] overflow-auto rounded-md border bg-muted/20 p-4">
        <Markdown text={report} />
      </div>
    );
  } else {
    content = (
      <div className="flex flex-col items-center justify-center gap-2 rounded-md border border-dashed py-16 text-muted-foreground text-sm">
        <FileTextIcon className="size-8 opacity-40" />
        {t("No report yet")}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <DeliverableReportCard taskId={taskId} />
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="flex items-center gap-2 text-sm">
            <FileTextIcon className="size-4" /> {t("Penetration test report (Markdown)")}
          </CardTitle>
          <div className="flex gap-2">
            {report && (
              <Button size="sm" variant="outline" onClick={copy}>
                {copied ? <CheckIcon /> : <CopyIcon />} {t("Copy")}
              </Button>
            )}
          </div>
        </CardHeader>
        <CardContent>{content}</CardContent>
      </Card>
    </div>
  );
}
