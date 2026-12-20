import { useQuery } from '@tanstack/react-query';
import { ChevronRight, Folder, FolderOpen, GitBranch, Layers, Plus, Search, SlidersHorizontal } from 'lucide-react';
import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { api } from '../api';
import { GitPanel } from '../components/GitPanel';
import { PhaseBadge } from '../components/PhaseBadge';
import { Empty, ErrorNote, Loading, PageHeader, Tag } from '../components/ui';
import { folderTree, inFolder, splitFolder, type FolderNode } from '../folders';
import type { Project, RunbookSummary } from '../types';

function matches(rb: RunbookSummary, q: string, tag: string) {
  if (tag && !rb.tags.includes(tag)) return false;
  if (!q) return true;
  const hay = `${rb.name} ${rb.namespace} ${rb.folder ?? ''} ${rb.description} ${rb.tags.join(' ')}`.toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .every((w) => hay.includes(w));
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

const sideItem = (active: boolean) =>
  `flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors ${
    active
      ? 'bg-signal-500/10 font-medium text-signal-700 dark:text-signal-400'
      : 'text-ink-600 hover:bg-ink-100 hover:text-ink-900 dark:text-ink-300 dark:hover:bg-ink-800 dark:hover:text-ink-50'
  }`;

function Count({ n, active }: { n: number; active?: boolean }) {
  return (
    <span className={`ml-auto text-xs tabular-nums ${active ? 'text-signal-600 dark:text-signal-400' : 'text-ink-400'}`}>{n}</span>
  );
}

function parentOf(path: string) {
  return path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
}

function FolderTree({
  nodes,
  selected,
  onSelect,
  depth = 0,
}: {
  nodes: FolderNode[];
  selected: string;
  onSelect: (path: string) => void;
  depth?: number;
}) {
  return (
    <ul className={depth ? 'mt-0.5 ml-4 border-l border-ink-200 pl-1.5 dark:border-ink-700' : 'mt-0.5'}>
      {nodes.map((n) => {
        const active = selected === n.path;
        const open = active || selected.startsWith(`${n.path}/`);
        const Icon = open ? FolderOpen : Folder;
        return (
          <li key={n.path}>
            <button
              type="button"
              onClick={() => onSelect(active ? parentOf(n.path) : n.path)}
              aria-current={active ? 'true' : undefined}
              aria-expanded={n.children.length ? open : undefined}
              className={sideItem(active)}
            >
              <Icon className="size-4 shrink-0 opacity-60" aria-hidden />
              <span className="truncate">{n.name}</span>
              <Count n={n.count} active={active} />
            </button>
            {open && n.children.length > 0 && (
              <FolderTree nodes={n.children} selected={selected} onSelect={onSelect} depth={depth + 1} />
            )}
          </li>
        );
      })}
    </ul>
  );
}

function RunbookCard({ rb }: { rb: RunbookSummary }) {
  const f = splitFolder(rb.folder).join(' / ');
  return (
    <Link
      to={`/runbooks/${rb.namespace}/${rb.name}`}
      className="group flex h-full flex-col rounded-xl border border-ink-200 bg-white p-5 transition hover:border-signal-500/50 hover:shadow-[0_2px_12px_-4px] hover:shadow-signal-500/20 dark:border-ink-800 dark:bg-ink-900 dark:hover:border-signal-500/40"
    >
      <span className="flex min-h-5 items-center gap-1.5 text-xs text-ink-400">
        {f && (
          <>
            <Folder className="size-3.5 shrink-0" aria-hidden />
            <span className="truncate">{f}</span>
          </>
        )}
      </span>
      <span className="mt-1.5 font-semibold text-ink-900 group-hover:text-signal-700 dark:text-ink-50 dark:group-hover:text-signal-400">
        {rb.name}
      </span>
      <span className="mt-1 line-clamp-2 flex-1 text-sm text-ink-500 dark:text-ink-400">
        {rb.description || <span className="italic">No description</span>}
      </span>
      <span className="mt-4 flex flex-wrap items-center gap-1.5">
        {rb.lastRunPhase ? (
          <PhaseBadge phase={rb.lastRunPhase} />
        ) : (
          <span className="rounded-full border border-dashed border-ink-300 px-2 py-0.5 text-xs text-ink-400 dark:border-ink-700">Never run</span>
        )}
        <span className="ml-auto flex flex-wrap justify-end gap-1.5">
          {rb.tags.map((t) => (
            <Tag key={t}>{t}</Tag>
          ))}
        </span>
      </span>
    </Link>
  );
}

function CardGrid({ runbooks }: { runbooks: RunbookSummary[] }) {
  return (
    <ul className="grid gap-4 sm:grid-cols-2 2xl:grid-cols-3">
      {runbooks.map((rb) => (
        <li key={`${rb.namespace}/${rb.name}`}>
          <RunbookCard rb={rb} />
        </li>
      ))}
    </ul>
  );
}

export function Runbooks() {
  const runbooks = useQuery({ queryKey: ['runbooks'], queryFn: api.runbooks, refetchInterval: 10_000 });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, staleTime: 30_000 });
  const [search, setSearch] = useSearchParams();
  const [q, setQ] = useState('');
  const [tag, setTag] = useState('');

  const all = useMemo(() => runbooks.data ?? [], [runbooks.data]);
  const projectList: Project[] = useMemo(() => {
    if (projects.data) return projects.data;
    // until projects load, or if they fail, namespaces still group the catalog
    return [...new Set(all.map((r) => r.namespace))].sort().map((ns) => ({
      namespace: ns,
      name: ns,
      runbooks: all.filter((r) => r.namespace === ns).length,
      canSync: false,
      canCreate: false,
    }));
  }, [projects.data, all]);
  const many = projectList.length > 1;
  const wanted = search.get('project') ?? '';
  const project = many ? (projectList.some((p) => p.namespace === wanted) ? wanted : '') : (projectList[0]?.namespace ?? '');
  const folder = project ? splitFolder(search.get('folder') ?? '').join('/') : '';

  const inProject = useMemo(() => all.filter((rb) => !project || rb.namespace === project), [all, project]);
  const tree = useMemo(() => (project ? folderTree(inProject) : []), [project, inProject]);
  const tags = useMemo(() => [...new Set(inProject.flatMap((r) => r.tags))].sort(), [inProject]);
  const shown = inProject
    .filter((rb) => inFolder(rb.folder, folder) && matches(rb, q, tag))
    .sort((a, b) => (a.folder ?? '').localeCompare(b.folder ?? '') || a.name.localeCompare(b.name));

  const go = (next: { project?: string; folder?: string }) => {
    const p = new URLSearchParams();
    const proj = next.project ?? project;
    if (proj && many) p.set('project', proj);
    if (next.folder) p.set('folder', next.folder);
    setSearch(p, { replace: true });
  };

  const current = projectList.find((p) => p.namespace === project);
  const title = many && current ? current.name : 'Runbooks';
  const subtitle =
    many && current
      ? current.description || plural(current.runbooks, 'runbook', 'runbooks')
      : many
        ? `${plural(all.length, 'runbook', 'runbooks')} in ${plural(projectList.length, 'project', 'projects')}`
        : all.length
          ? plural(all.length, 'runbook', 'runbooks')
          : '';
  const filtered = q || tag;

  return (
    <>
      <PageHeader title={title}>
        {current?.canCreate && (
          <Link
            to={`/projects/${current.namespace}/new`}
            className="inline-flex items-center gap-1.5 rounded-lg bg-signal-600 px-3.5 py-2 text-sm font-medium text-white hover:bg-signal-700 dark:bg-signal-500 dark:text-ink-950 dark:hover:bg-signal-400"
          >
            <Plus className="size-4" aria-hidden /> New runbook
          </Link>
        )}
      </PageHeader>
      {subtitle && <p className="-mt-6 mb-8 max-w-3xl text-ink-500 dark:text-ink-400">{subtitle}</p>}
      {runbooks.isPending && <Loading />}
      {runbooks.error && <ErrorNote error={runbooks.error} />}
      {current?.git && <GitPanel project={current} />}
      {runbooks.data && all.length === 0 && (
        <Empty title="No runbooks yet">
          Runbooks are Kubernetes objects. Apply one with <code className="font-mono text-xs">kubectl apply -f</code> and it
          shows up here.
        </Empty>
      )}
      {all.length > 0 && (
        <div className={many || tree.length ? 'grid items-start gap-8 lg:grid-cols-[16rem_minmax(0,1fr)]' : ''}>
          {(many || tree.length > 0) && (
            <aside className="space-y-5 rounded-xl border border-ink-200 bg-white p-3 lg:sticky lg:top-8 dark:border-ink-800 dark:bg-ink-900">
              {many && (
                <nav aria-label="Projects">
                  <h2 className="mb-1 px-2.5 pt-1 text-[11px] font-semibold tracking-wider text-ink-400 uppercase">Projects</h2>
                  <ul>
                    <li>
                      <button type="button" onClick={() => go({ project: '' })} aria-current={!project ? 'true' : undefined} className={sideItem(!project)}>
                        <Layers className="size-4 shrink-0 opacity-60" aria-hidden />
                        All projects
                        <Count n={all.length} active={!project} />
                      </button>
                    </li>
                    {projectList.map((p) => {
                      const active = project === p.namespace;
                      return (
                        <li key={p.namespace}>
                          <button
                            type="button"
                            onClick={() => go({ project: p.namespace })}
                            aria-current={active ? 'true' : undefined}
                            className={sideItem(active)}
                            title={p.name === p.namespace ? p.namespace : `${p.name} (${p.namespace})`}
                          >
                            <span className={`size-2 shrink-0 rounded-sm ${active ? 'bg-signal-500' : 'bg-ink-300 dark:bg-ink-600'}`} aria-hidden />
                            <span className="truncate">{p.name}</span>
                            {p.git && (
                              <GitBranch
                                className={`size-3.5 shrink-0 ${p.git.message ? 'text-rose-500' : 'opacity-50'}`}
                                aria-label={p.git.message ? 'Synced from Git, last sync failed' : 'Synced from Git'}
                              />
                            )}
                            <Count n={p.runbooks} active={active} />
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                </nav>
              )}
              {tree.length > 0 && (
                <nav aria-label="Folders" className={many ? 'border-t border-ink-100 pt-4 dark:border-ink-800' : ''}>
                  <h2 className="mb-1 px-2.5 pt-1 text-[11px] font-semibold tracking-wider text-ink-400 uppercase">Folders</h2>
                  <button type="button" onClick={() => go({ folder: '' })} aria-current={!folder ? 'true' : undefined} className={sideItem(!folder)}>
                    <FolderOpen className="size-4 shrink-0 opacity-60" aria-hidden />
                    Everything
                    <Count n={inProject.length} active={!folder} />
                  </button>
                  <FolderTree nodes={tree} selected={folder} onSelect={(f) => go({ folder: f })} />
                </nav>
              )}
            </aside>
          )}

          <div className="min-w-0">
            <div className="mb-6 space-y-3">
              <label className="relative block">
                <span className="sr-only">Search runbooks</span>
                <Search className="pointer-events-none absolute top-1/2 left-3.5 size-4 -translate-y-1/2 text-ink-400" aria-hidden />
                <input
                  type="search"
                  value={q}
                  onChange={(e) => setQ(e.target.value)}
                  placeholder="Search by name, folder, description or tag"
                  className="w-full rounded-xl border border-ink-200 bg-white py-2.5 pr-3 pl-10 text-sm shadow-xs placeholder:text-ink-400 focus:border-signal-500 focus:ring-2 focus:ring-signal-500/20 focus:outline-none dark:border-ink-800 dark:bg-ink-900"
                />
              </label>
              {tags.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter by tag">
                  <SlidersHorizontal className="mr-1 size-3.5 text-ink-400" aria-hidden />
                  {tags.map((t) => (
                    <button
                      key={t}
                      type="button"
                      aria-pressed={tag === t}
                      onClick={() => setTag(tag === t ? '' : t)}
                      className={`rounded-full border px-3 py-1 text-xs font-medium transition-colors ${
                        tag === t
                          ? 'border-signal-500 bg-signal-500/10 text-signal-700 dark:text-signal-400'
                          : 'border-ink-200 bg-white text-ink-600 hover:border-ink-300 dark:border-ink-800 dark:bg-ink-900 dark:text-ink-400 dark:hover:border-ink-700'
                      }`}
                    >
                      {t}
                    </button>
                  ))}
                </div>
              )}
            </div>

            {folder && (
              <nav aria-label="Folder path" className="mb-4 flex flex-wrap items-center gap-1 text-sm text-ink-500 dark:text-ink-400">
                <button type="button" onClick={() => go({ folder: '' })} className="hover:text-ink-900 hover:underline dark:hover:text-ink-50">
                  {current?.name ?? project}
                </button>
                {splitFolder(folder).map((part, i, parts) => {
                  const path = parts.slice(0, i + 1).join('/');
                  const last = i === parts.length - 1;
                  return (
                    <span key={path} className="flex items-center gap-1">
                      <ChevronRight className="size-3.5 text-ink-300 dark:text-ink-600" aria-hidden />
                      {last ? (
                        <span className="font-medium text-ink-900 dark:text-ink-50" aria-current="page">
                          {part}
                        </span>
                      ) : (
                        <button type="button" onClick={() => go({ folder: path })} className="hover:text-ink-900 hover:underline dark:hover:text-ink-50">
                          {part}
                        </button>
                      )}
                    </span>
                  );
                })}
              </nav>
            )}

            {shown.length === 0 ? (
              <Empty title="No runbook matches">
                {filtered ? 'Try another word, or clear the tag filter.' : 'This folder is empty.'}
              </Empty>
            ) : many && !project ? (
              <div className="space-y-10">
                {projectList
                  .map((p) => ({ p, items: shown.filter((rb) => rb.namespace === p.namespace) }))
                  .filter(({ items }) => items.length > 0)
                  .map(({ p, items }) => (
                    <section key={p.namespace} aria-labelledby={`project-${p.namespace}`}>
                      <h2 id={`project-${p.namespace}`} className="mb-3 flex items-baseline gap-2">
                        <button
                          type="button"
                          onClick={() => go({ project: p.namespace })}
                          className="text-lg font-semibold text-ink-900 hover:underline dark:text-ink-50"
                        >
                          {p.name}
                        </button>
                        <span className="text-sm text-ink-400">{plural(items.length, 'runbook', 'runbooks')}</span>
                      </h2>
                      <CardGrid runbooks={items} />
                    </section>
                  ))}
              </div>
            ) : (
              <CardGrid runbooks={shown} />
            )}
          </div>
        </div>
      )}
    </>
  );
}
