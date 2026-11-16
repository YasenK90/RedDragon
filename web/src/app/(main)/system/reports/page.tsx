"use client";

import * as React from "react";

import { DownloadIcon, FileOutputIcon, PlusIcon, SaveIcon, Trash2Icon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { api } from "@/lib/api";
import type { ReportPerson, ReportRecord, ReportSettings, ReportTemplate } from "@/lib/types";

// Reports (System): org-level cover settings (issuer, logo, personnel, CVSS),
// named cover templates, and the register of generated deliverables. The
// generation itself lives on a task's Report tab.
export default function ReportsPage() {
  const [settings, setSettings] = React.useState<ReportSettings | null>(null);
  const [companyName, setCompanyName] = React.useState("");
  const [companyNameEn, setCompanyNameEn] = React.useState("");
  const [logoPath, setLogoPath] = React.useState("");
  const [logoPreview, setLogoPreview] = React.useState("");
  const [personnel, setPersonnel] = React.useState<ReportPerson[]>([]);
  const [cvssVersion, setCvssVersion] = React.useState("3.1");
  const [savingSettings, setSavingSettings] = React.useState(false);

  const [templates, setTemplates] = React.useState<ReportTemplate[]>([]);
  const [templateOpen, setTemplateOpen] = React.useState(false);
  const [template, setTemplate] = React.useState<Partial<ReportTemplate> & { name: string }>({ name: "" });

  const [reports, setReports] = React.useState<ReportRecord[]>([]);

  const load = React.useCallback(() => {
    api
      .reportSettings()
      .then((rs) => {
        setSettings(rs);
        setCompanyName(rs.company_name ?? "");
        setCompanyNameEn(rs.company_name_en ?? "");
        setLogoPath(rs.logo_path ?? "");
        setLogoPreview(rs.logo_path ? `/api/report-assets/${rs.logo_path.split("/").pop()}` : "");
        setPersonnel(rs.personnel?.length ? rs.personnel : [{ name: "", role: "", contact: "" }]);
        setCvssVersion(rs.cvss_version || "3.1");
      })
      .catch((e) => toast.error("Failed to load report settings: " + (e as Error).message));
    api
      .reportTemplates()
      .then(setTemplates)
      .catch(() => {});
    api
      .reports()
      .then(setReports)
      .catch(() => {});
  }, []);
  React.useEffect(load, [load]);

  async function saveSettings() {
    if (savingSettings) return;
    setSavingSettings(true);
    try {
      await api.saveReportSettings({
        company_name: companyName,
        company_name_en: companyNameEn,
        logo_path: logoPath,
        personnel: personnel.filter((p) => p.name.trim() || p.role.trim()),
        cvss_version: cvssVersion,
      });
      toast.success("Report settings saved");
    } catch (e) {
      toast.error("Save failed: " + (e as Error).message);
    } finally {
      setSavingSettings(false);
    }
  }

  async function uploadLogo(file: File) {
    try {
      const r = await api.uploadReportLogo(file);
      setLogoPath(r.logo_path);
      setLogoPreview(r.url);
      toast.info("Logo uploaded — click Save to apply it");
    } catch (e) {
      toast.error("Upload failed: " + (e as Error).message);
    }
  }

  async function saveTemplate() {
    if (!template.name.trim()) {
      toast.error("Template name is required");
      return;
    }
    try {
      await api.saveReportTemplate({ ...template, name: template.name.trim() });
      toast.success(template.id ? "Template updated" : "Template created");
      setTemplateOpen(false);
      setTemplate({ name: "" });
      api
        .reportTemplates()
        .then(setTemplates)
        .catch(() => {});
    } catch (e) {
      toast.error("Save failed: " + (e as Error).message);
    }
  }

  function editTemplate(t: ReportTemplate) {
    setTemplate({ ...t });
    setTemplateOpen(true);
  }

  return (
    <div className="flex flex-1 flex-col gap-4 p-4 lg:p-6">
      {/* Cover settings */}
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="flex items-center gap-2 text-sm">
            <FileOutputIcon className="size-4" /> Report cover settings
          </CardTitle>
          <Button size="sm" onClick={saveSettings} disabled={savingSettings}>
            <SaveIcon /> Save
          </Button>
        </CardHeader>
        <CardContent className="grid gap-4">
          <div className="grid gap-4 md:grid-cols-2">
            <div className="grid gap-1.5">
              <Label htmlFor="rp-company">Report issuer (default language)</Label>
              <Input
                id="rp-company"
                value={companyName}
                onChange={(e) => setCompanyName(e.target.value)}
                placeholder="e.g. RedDragon Security Services"
              />
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="rp-company-en">Report issuer (English)</Label>
              <Input
                id="rp-company-en"
                value={companyNameEn}
                onChange={(e) => setCompanyNameEn(e.target.value)}
                placeholder="e.g. RedDragon Security Services"
              />
            </div>
            <div className="grid gap-1.5">
              <Label>CVSS version</Label>
              <Select value={cvssVersion} onValueChange={setCvssVersion}>
                <SelectTrigger className="w-40">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="3.1">CVSS 3.1</SelectItem>
                  <SelectItem value="4.0">CVSS 4.0</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label>Logo</Label>
              <div className="flex items-center gap-2">
                <Input
                  value={logoPath}
                  onChange={(e) => setLogoPath(e.target.value)}
                  placeholder="report_assets/logo-…"
                  className="font-mono text-xs"
                  readOnly
                />
                <label>
                  <input
                    type="file"
                    accept=".png,.jpg,.jpeg,.svg,.webp"
                    className="hidden"
                    onChange={(e) => e.target.files?.[0] && uploadLogo(e.target.files[0])}
                  />
                  <Button
                    asChild={false}
                    size="sm"
                    variant="outline"
                    type="button"
                    onClick={(e) => (e.currentTarget.previousElementSibling as HTMLInputElement)?.click()}
                  >
                    <UploadIcon /> Upload
                  </Button>
                </label>
                {logoPreview && (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={logoPreview} alt="logo preview" className="h-8 max-w-24 border object-contain" />
                )}
              </div>
            </div>
          </div>
          <div className="grid gap-2">
            <Label>Personnel</Label>
            {personnel.map((p, i) => (
              <div key={i} className="flex flex-wrap items-center gap-2">
                <Input
                  value={p.name}
                  onChange={(e) =>
                    setPersonnel(personnel.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))
                  }
                  placeholder="Name"
                  className="w-44"
                />
                <Input
                  value={p.role}
                  onChange={(e) =>
                    setPersonnel(personnel.map((x, j) => (j === i ? { ...x, role: e.target.value } : x)))
                  }
                  placeholder="Role (e.g. Lead / Pentester)"
                  className="w-56"
                />
                <Input
                  value={p.contact}
                  onChange={(e) =>
                    setPersonnel(personnel.map((x, j) => (j === i ? { ...x, contact: e.target.value } : x)))
                  }
                  placeholder="Contact (optional)"
                  className="w-56"
                />
                <Button size="icon" variant="ghost" onClick={() => setPersonnel(personnel.filter((_, j) => j !== i))}>
                  <Trash2Icon className="size-4" />
                </Button>
              </div>
            ))}
            <Button
              size="sm"
              variant="outline"
              className="w-fit"
              onClick={() => setPersonnel([...personnel, { name: "", role: "", contact: "" }])}
            >
              <PlusIcon /> Add person
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* Templates */}
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="text-sm">Named templates</CardTitle>
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setTemplate({ name: "" });
              setTemplateOpen(true);
            }}
          >
            <PlusIcon /> New template
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          {templates.length === 0 && (
            <p className="text-muted-foreground text-sm">
              No templates yet — a template presets issuer / logo / personnel / CVSS / language for a report run.
            </p>
          )}
          {templates.map((t) => (
            <div key={t.id} className="flex items-center justify-between rounded-md border px-3 py-2">
              <div className="flex min-w-0 items-center gap-2">
                <span className="truncate text-sm font-medium">{t.name}</span>
                <Badge variant="outline" className="shrink-0">
                  {t.locale || "zh-CN"}
                </Badge>
                <span className="truncate text-muted-foreground text-xs">{t.company_name || "—"}</span>
              </div>
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => editTemplate(t)}>
                  Edit
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  onClick={() =>
                    api
                      .deleteReportTemplate(t.id)
                      .then(load)
                      .catch((e) => toast.error((e as Error).message))
                  }
                >
                  <Trash2Icon className="size-4" />
                </Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* Generated reports */}
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">Generated reports</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          {reports.length === 0 && (
            <p className="text-muted-foreground text-sm">
              Nothing generated yet — generate a deliverable from a task&apos;s Report tab.
            </p>
          )}
          {reports.map((r) => (
            <div key={r.id} className="flex items-center justify-between rounded-md border px-3 py-2">
              <div className="flex min-w-0 flex-col">
                <span className="truncate text-sm">{r.filename}</span>
                <span className="truncate text-muted-foreground text-xs">
                  {r.task_desc || (r.task_id ? `task ${r.task_id}` : "—")} · {new Date(r.created_at).toLocaleString()} ·{" "}
                  {(r.size / 1024).toFixed(0)} KB
                </span>
              </div>
              <div className="flex gap-1">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => api.downloadReportByID(r.id).catch((e) => toast.error((e as Error).message))}
                >
                  <DownloadIcon /> Download
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  onClick={() =>
                    api
                      .deleteReport(r.id)
                      .then(load)
                      .catch((e) => toast.error((e as Error).message))
                  }
                >
                  <Trash2Icon className="size-4" />
                </Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* Template editor sheet */}
      <Sheet open={templateOpen} onOpenChange={setTemplateOpen}>
        <SheetContent className="w-[480px] overflow-y-auto sm:max-w-[480px]">
          <SheetHeader>
            <SheetTitle>{template.id ? "Edit template" : "New template"}</SheetTitle>
            <SheetDescription>
              Presets issuer / logo / personnel / CVSS / language; selected when generating a report.
            </SheetDescription>
          </SheetHeader>
          <div className="flex flex-col gap-3 px-4 pb-6">
            <div className="grid gap-1.5">
              <Label>Name</Label>
              <Input value={template.name ?? ""} onChange={(e) => setTemplate({ ...template, name: e.target.value })} />
            </div>
            <div className="grid gap-1.5">
              <Label>Issuer (default language)</Label>
              <Input
                value={template.company_name ?? ""}
                onChange={(e) => setTemplate({ ...template, company_name: e.target.value })}
              />
            </div>
            <div className="grid gap-1.5">
              <Label>Issuer (English)</Label>
              <Input
                value={template.company_name_en ?? ""}
                onChange={(e) => setTemplate({ ...template, company_name_en: e.target.value })}
              />
            </div>
            <div className="grid gap-1.5">
              <Label>Logo path (relative under data dir)</Label>
              <Input
                value={template.logo_path ?? ""}
                onChange={(e) => setTemplate({ ...template, logo_path: e.target.value })}
                placeholder="report_assets/logo-…"
                className="font-mono text-xs"
              />
            </div>
            <div className="grid gap-1.5">
              <Label>CVSS version</Label>
              <Select
                value={template.cvss_version ?? "3.1"}
                onValueChange={(v) => setTemplate({ ...template, cvss_version: v })}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="3.1">CVSS 3.1</SelectItem>
                  <SelectItem value="4.0">CVSS 4.0</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label>Report language</Label>
              <Select value={template.locale ?? "zh-CN"} onValueChange={(v) => setTemplate({ ...template, locale: v })}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="zh-CN">简体中文 (zh-CN)</SelectItem>
                  <SelectItem value="zh-TW">繁體中文 (zh-TW)</SelectItem>
                  <SelectItem value="en-US">English (en-US)</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-2">
              <Label>Personnel (optional override)</Label>
              {(template.personnel ?? []).map((p, i) => (
                <div key={i} className="flex items-center gap-2">
                  <Input
                    value={p.name}
                    onChange={(e) =>
                      setTemplate({
                        ...template,
                        personnel: (template.personnel ?? []).map((x, j) =>
                          j === i ? { ...x, name: e.target.value } : x,
                        ),
                      })
                    }
                    placeholder="Name"
                    className="w-36"
                  />
                  <Input
                    value={p.role}
                    onChange={(e) =>
                      setTemplate({
                        ...template,
                        personnel: (template.personnel ?? []).map((x, j) =>
                          j === i ? { ...x, role: e.target.value } : x,
                        ),
                      })
                    }
                    placeholder="Role"
                    className="w-44"
                  />
                  <Button
                    size="icon"
                    variant="ghost"
                    onClick={() =>
                      setTemplate({ ...template, personnel: (template.personnel ?? []).filter((_, j) => j !== i) })
                    }
                  >
                    <Trash2Icon className="size-4" />
                  </Button>
                </div>
              ))}
              <Button
                size="sm"
                variant="outline"
                className="w-fit"
                onClick={() =>
                  setTemplate({
                    ...template,
                    personnel: [...(template.personnel ?? []), { name: "", role: "", contact: "" }],
                  })
                }
              >
                <PlusIcon /> Add person
              </Button>
            </div>
            <Button onClick={saveTemplate} className="w-fit">
              <SaveIcon /> Save template
            </Button>
          </div>
        </SheetContent>
      </Sheet>
    </div>
  );
}
