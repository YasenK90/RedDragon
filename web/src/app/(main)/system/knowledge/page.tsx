"use client";

import * as React from "react";

import { DatabaseIcon, FileUpIcon, PlusIcon, RefreshCwIcon, SaveIcon, SearchIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { KnowledgeConfig, KnowledgeDoc, KnowledgeHit, KnowledgeLog } from "@/lib/types";

// Knowledge base (System): the two-layer RAG admin — embedder config, the
// global document library (task docs are managed from a task's knowledge tab),
// a search preview, and the retrieval audit log. Without pgvector the semantic
// layer is disabled and search degrades to keyword mode.

export default function KnowledgePage() {
  const [docs, setDocs] = React.useState<KnowledgeDoc[]>([]);
  const [config, setConfig] = React.useState<KnowledgeConfig | null>(null);
  const [apiKey, setApiKey] = React.useState("");
  const [savingConfig, setSavingConfig] = React.useState(false);
  const [testing, setTesting] = React.useState(false);
  const [reindexing, setReindexing] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const [hits, setHits] = React.useState<KnowledgeHit[] | null>(null);
  const [logs, setLogs] = React.useState<KnowledgeLog[]>([]);
  const [editorOpen, setEditorOpen] = React.useState(false);
  const [doc, setDoc] = React.useState<Partial<KnowledgeDoc> & { title: string }>({ title: "", scope: "global" });

  const load = React.useCallback(() => {
    api.knowledgeDocs().then(setDocs).catch(() => {});
    api.knowledgeConfig().then(setConfig).catch(() => {});
    api.knowledgeLogs().then((r) => setLogs(r.logs ?? [])).catch(() => {});
  }, []);
  React.useEffect(load, [load]);

  async function saveConfig() {
    if (!config || savingConfig) return;
    setSavingConfig(true);
    try {
      await api.saveKnowledgeConfig({
        enabled: config.enabled,
        base_url: config.base_url,
        model: config.model,
        api_key: apiKey, // blank = keep stored key
        dim: config.dim,
        provider: config.provider,
      });
      toast.success("Embedder config saved");
      api.knowledgeConfig().then(setConfig).catch(() => {});
    } catch (e) {
      toast.error("Save failed: " + (e as Error).message);
    } finally {
      setSavingConfig(false);
    }
  }

  async function testEmbedder() {
    setTesting(true);
    try {
      const r = await api.testKnowledgeEmbedder();
      toast.success(`Embedder OK · dim ${r.dim}`);
    } catch (e) {
      toast.error("Embedder test failed: " + (e as Error).message);
    } finally {
      setTesting(false);
    }
  }

  async function reindex() {
    setReindexing(true);
    try {
      const r = await api.reindexKnowledge();
      toast.success(`Re-indexed ${r.indexed} doc(s)`);
      load();
    } catch (e) {
      toast.error("Re-index failed: " + (e as Error).message);
    } finally {
      setReindexing(false);
    }
  }

  async function search() {
    if (!query.trim()) return;
    try {
      const r = await api.searchKnowledge(query, undefined, 8);
      setHits(r.hits ?? []);
    } catch (e) {
      toast.error("Search failed: " + (e as Error).message);
    }
  }

  async function saveDoc() {
    if (!doc.title.trim()) {
      toast.error("Title is required");
      return;
    }
    try {
      if (doc.id) {
        await api.updateKnowledgeDoc(String(doc.id), doc.category ?? "", doc.title, doc.content ?? "");
      } else {
        await api.createKnowledgeDoc(doc.category ?? "", doc.title, doc.content ?? "", "global");
      }
      toast.success(doc.id ? "Document updated" : "Document added");
      setEditorOpen(false);
      setDoc({ title: "", scope: "global" });
      load();
    } catch (e) {
      toast.error("Save failed: " + (e as Error).message);
    }
  }

  async function uploadDoc(file: File) {
    try {
      await api.uploadKnowledgeDoc(file, "global");
      toast.success(`Uploaded ${file.name}`);
      load();
    } catch (e) {
      toast.error("Upload failed: " + (e as Error).message);
    }
  }

  return (
    <div className="flex flex-1 flex-col gap-4 p-4 lg:p-6">
      {/* Embedder config */}
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="flex items-center gap-2 text-sm">
            <DatabaseIcon className="size-4" /> Semantic retrieval (embedder)
            {config?.vector_available === false && <Badge variant="outline">pgvector unavailable — keyword fallback</Badge>}
            {config?.vector_available && !config?.enabled && <Badge variant="outline">semantic disabled — keyword fallback</Badge>}
            {config?.semantic_ready && <Badge variant="outline">semantic ready</Badge>}
          </CardTitle>
          <div className="flex gap-2">
            <Button size="sm" variant="outline" onClick={reindex} disabled={reindexing}>
              <RefreshCwIcon /> {reindexing ? "Re-indexing…" : "Re-index all"}
            </Button>
            <Button size="sm" variant="outline" onClick={testEmbedder} disabled={testing}>
              {testing ? "Testing…" : "Test embedder"}
            </Button>
            <Button size="sm" onClick={saveConfig} disabled={savingConfig}>
              <SaveIcon /> Save
            </Button>
          </div>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <div className="flex items-center gap-3">
            <Switch checked={config?.enabled ?? false} onCheckedChange={(v) => setConfig(config ? { ...config, enabled: v } : config)} />
            <Label>Enable semantic search</Label>
          </div>
          <div className="grid gap-1.5">
            <Label>Embedding endpoint (OpenAI-compatible)</Label>
            <Input value={config?.base_url ?? ""} onChange={(e) => setConfig(config ? { ...config, base_url: e.target.value } : config)} className="font-mono text-xs" />
          </div>
          <div className="grid gap-1.5">
            <Label>Embedding API dialect</Label>
            <Select value={config?.provider || "openai"} onValueChange={(v) => setConfig(config ? { ...config, provider: v === "openai" ? "" : v } : config)}>
              <SelectTrigger className="w-56">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="openai">OpenAI-compatible (/embeddings)</SelectItem>
                <SelectItem value="nvidia">NVIDIA (input_type / modality / truncate)</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-1.5">
            <Label>Model</Label>
            <Input value={config?.model ?? ""} onChange={(e) => setConfig(config ? { ...config, model: e.target.value } : config)} className="font-mono text-xs" />
          </div>
          <div className="grid gap-1.5">
            <Label>API key {config?.has_key ? "(stored — leave blank to keep)" : ""}</Label>
            <Input type="password" value={apiKey} onChange={(e) => setApiKey(e.target.value)} placeholder={config?.has_key ? "••••••••" : "sk-…"} />
          </div>
          <div className="grid gap-1.5">
            <Label>Vector dimension</Label>
            <Input
              type="number"
              value={config?.dim ?? 1024}
              onChange={(e) => setConfig(config ? { ...config, dim: Number(e.target.value) || 1024 } : config)}
            />
          </div>
          <p className="text-muted-foreground text-xs md:col-span-2">
            The knowledge base gives agents task-aware retrieval over global security knowledge and per-task material. Search always works:
            without a working embedder it falls back to keyword search. Changing the model requires re-indexing (stale-model vectors are
            ignored automatically). Task-scoped documents never leak across tasks: retrieval is bounded to global + the searching task.
          </p>
        </CardContent>
      </Card>

      {/* Documents */}
      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="text-sm">Global documents ({config?.docs_global ?? docs.length})</CardTitle>
          <div className="flex gap-2">
            <label>
              <input
                type="file"
                className="hidden"
                accept=".txt,.md,.json,.csv,.xml,.html,.pdf,.docx"
                onChange={(e) => e.target.files?.[0] && uploadDoc(e.target.files[0])}
              />
              <Button size="sm" variant="outline" type="button" onClick={(e) => (e.currentTarget.parentElement as HTMLInputElement).click?.()}>
                <FileUpIcon /> Upload
              </Button>
            </label>
            <Button
              size="sm"
              onClick={() => {
                setDoc({ title: "", scope: "global" });
                setEditorOpen(true);
              }}
            >
              <PlusIcon /> Add document
            </Button>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          {docs.length === 0 && <p className="text-muted-foreground text-sm">No documents yet — add methodology notes, vulnerability patterns or engagement rules the agents should consult.</p>}
          {docs.map((d) => (
            <div key={d.id} className="flex items-center justify-between rounded-md border px-3 py-2">
              <div className="flex min-w-0 items-center gap-2">
                <Badge variant="outline" className="shrink-0">
                  {d.category || "uncategorized"}
                </Badge>
                <span className="truncate text-sm">{d.title}</span>
                <span className="shrink-0 text-muted-foreground text-xs">{(d.bytes / 1024).toFixed(1)} KB</span>
                {d.indexed && <Badge variant="outline" className="shrink-0">indexed</Badge>}
              </div>
              <div className="flex gap-1">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    setDoc({ ...d });
                    setEditorOpen(true);
                  }}
                >
                  Edit
                </Button>
                <Button size="icon" variant="ghost" onClick={() => api.deleteKnowledgeDoc(String(d.id)).then(load).catch((e) => toast.error((e as Error).message))}>
                  <Trash2Icon className="size-4" />
                </Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* Search preview */}
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">Search preview</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-3">
          <div className="flex gap-2">
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="What the agents would search for…" onKeyDown={(e) => e.key === "Enter" && search()} />
            <Button size="sm" onClick={search}>
              <SearchIcon /> Search
            </Button>
          </div>
          {hits && hits.length === 0 && <p className="text-muted-foreground text-sm">No hits.</p>}
          {hits?.map((h) => (
            <div key={h.doc_id} className="rounded-md border p-3">
              <div className="flex items-center gap-2 text-sm font-medium">
                <Badge variant="outline">{h.category || "—"}</Badge>
                {h.title}
                <span className="ml-auto text-muted-foreground text-xs">{(h.score * 100).toFixed(0)}% · {h.scope}</span>
              </div>
              <p className="mt-1 line-clamp-3 whitespace-pre-wrap text-muted-foreground text-xs">{h.content}</p>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* Retrieval logs */}
      <Card>
        <CardHeader>
          <CardTitle className="text-sm">Retrieval log (agent queries)</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-1.5">
          {logs.length === 0 && <p className="text-muted-foreground text-sm">No retrievals yet.</p>}
          {logs.map((l) => (
            <div key={l.id} className="flex items-center justify-between gap-3 rounded-md border px-3 py-1.5 text-xs">
              <span className="truncate font-mono">{l.query}</span>
              <span className="shrink-0 text-muted-foreground">
                {l.agent_key} · {l.mode} · {l.hits} hit(s) · {l.task_id ? `task ${l.task_id}` : "global"}
              </span>
            </div>
          ))}
        </CardContent>
      </Card>

      {/* Doc editor */}
      <Sheet open={editorOpen} onOpenChange={setEditorOpen}>
        <SheetContent className="w-[520px] sm:max-w-[520px]">
          <SheetHeader>
            <SheetTitle>{doc.id ? "Edit document" : "Add document"}</SheetTitle>
            <SheetDescription>Global documents are visible to every task; the content is chunked and embedded when semantic search is enabled.</SheetDescription>
          </SheetHeader>
          <div className="flex flex-col gap-3 px-4 pb-6">
            <div className="grid gap-1.5">
              <Label>Category</Label>
              <Input value={doc.category ?? ""} onChange={(e) => setDoc({ ...doc, category: e.target.value })} placeholder="e.g. vuln-patterns, methodology, rules" />
            </div>
            <div className="grid gap-1.5">
              <Label>Title</Label>
              <Input value={doc.title ?? ""} onChange={(e) => setDoc({ ...doc, title: e.target.value })} />
            </div>
            <div className="grid gap-1.5">
              <Label>Content</Label>
              <Textarea value={doc.content ?? ""} onChange={(e) => setDoc({ ...doc, content: e.target.value })} className="min-h-56 font-mono text-xs" />
            </div>
            <Button onClick={saveDoc} className="w-fit">
              <SaveIcon /> Save document
            </Button>
          </div>
        </SheetContent>
      </Sheet>
    </div>
  );
}
