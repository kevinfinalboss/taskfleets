import { useQuery } from '@tanstack/react-query';
import { ChevronRight, Folder, FolderOpen, Layers, Search } from 'lucide-react';
import { useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { api } from '../api';
import { PhaseDot } from '../components/PhaseBadge';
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

const sideItem = (active: boolean) =>
  `flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm transition-colors ${
    active
      ? 'bg-ink-100 font-medium text-ink-900 dark:bg-ink-800 dark:text-ink-50'
      : 'text-ink-600 hover:bg-ink-100/60 hover:text-ink-900 dark:text-ink-400 dark:hover:bg-ink-850 dark:hover:text-ink-100'
  }`;

function Count({ n }: { n: number }) {
  return <span className="ml-auto text-xs text-ink-400 tabular-nums">{n}</span>;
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
    <ul className={depth ? 'ml-3 border-l border-ink-200 pl-1.5 dark:border-ink-800' : ''}>
      {nodes.map((n) => {
        const active = selected === n.path;
        const open = selected === n.path || selected.startsWith(`${n.path}/`);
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
              <Icon className="size-4 shrink-0 text-ink-400" aria-hidden />
              <span className="truncate">{n.name}</span>
              <Count n={n.count} />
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

function parentOf(path: string) {
  return path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
}

function RunbookList({ runbooks, folder }: { runbooks: RunbookSummary[]; folder: string }) {
  return (
    <ul className="divide-y divide-ink-100 overflow-hidden rounded-xl border border-ink-200 bg-white dark:divide-ink-800 dark:border-ink-800 dark:bg-ink-900">
      {runbooks.map((rb) => {
        const f = splitFolder(rb.folder).join('/');
        // the path below the folder being looked at, if any
        const rest = folder ? f.slice(folder.length + 1) : f;
        return (
          <li key={`${rb.namespace}/${rb.name}`}>
            <Link
              to={`/runbooks/${rb.namespace}/${rb.name}`}
              className="group flex items-start gap-4 px-5 py-4 transition-colors hover:bg-ink-50 dark:hover:bg-ink-850"
            >
              <span className="mt-2">
                <PhaseDot phase={rb.lastRunPhase} />
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-baseline gap-x-2">
                  {rest && (
                    <span className="text-sm text-ink-400">
                      {rest.split('/').join(' / ')} /
                    </span>
                  )}
                  <span className="font-medium text-ink-900 group-hover:text-signal-700 dark:text-ink-50 dark:group-hover:text-signal-400">
                    {rb.name}
                  </span>
                </span>
                {rb.description && <span className="mt-0.5 block text-sm text-ink-500 dark:text-ink-400">{rb.description}</span>}
              </span>
              <span className="hidden shrink-0 flex-wrap justify-end gap-1.5 sm:flex">
                {rb.tags.map((t) => (
                  <Tag key={t}>{t}</Tag>
                ))}
              </span>
            </Link>
          </li>
        );
      })}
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

  return (
    <>
      <PageHeader title={title} />
      {many && current?.description && <p className="-mt-5 mb-8 max-w-2xl text-ink-600 dark:text-ink-300">{current.description}</p>}
      {runbooks.isPending && <Loading />}
      {runbooks.error && <ErrorNote error={runbooks.error} />}
      {runbooks.data && all.length === 0 && (
        <Empty title="No runbooks yet">
          Runbooks are Kubernetes objects. Apply one with <code className="font-mono text-xs">kubectl apply -f</code> and it
          shows up here.
        </Empty>
      )}
      {all.length > 0 && (
        <div className={many || tree.length ? 'grid gap-8 lg:grid-cols-[13rem_minmax(0,1fr)]' : ''}>
          {(many || tree.length > 0) && (
            <aside className="space-y-6 lg:sticky lg:top-8 lg:self-start">
              {many && (
                <nav aria-label="Projects">
                  <h2 className="mb-1.5 px-2 text-xs font-medium tracking-wide text-ink-400 uppercase">Projects</h2>
                  <ul>
                    <li>
                      <button type="button" onClick={() => go({ project: '' })} aria-current={!project ? 'true' : undefined} className={sideItem(!project)}>
                        <Layers className="size-4 shrink-0 text-ink-400" aria-hidden />
                        All projects
                        <Count n={all.length} />
                      </button>
                    </li>
                    {projectList.map((p) => (
                      <li key={p.namespace}>
                        <button
                          type="button"
                          onClick={() => go({ project: p.namespace })}
                          aria-current={project === p.namespace ? 'true' : undefined}
                          className={sideItem(project === p.namespace)}
                          title={p.name === p.namespace ? p.namespace : `${p.name} (${p.namespace})`}
                        >
                          <span className="truncate">{p.name}</span>
                          <Count n={p.runbooks} />
                        </button>
                      </li>
                    ))}
                  </ul>
                </nav>
              )}
              {tree.length > 0 && (
                <nav aria-label="Folders">
                  <h2 className="mb-1.5 px-2 text-xs font-medium tracking-wide text-ink-400 uppercase">Folders</h2>
                  <button type="button" onClick={() => go({ folder: '' })} aria-current={!folder ? 'true' : undefined} className={sideItem(!folder)}>
                    <FolderOpen className="size-4 shrink-0 text-ink-400" aria-hidden />
                    Everything
                    <Count n={inProject.length} />
                  </button>
                  <FolderTree nodes={tree} selected={folder} onSelect={(f) => go({ folder: f })} />
                </nav>
              )}
            </aside>
          )}

          <div className="min-w-0">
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

            <div className="mb-5 flex flex-wrap items-center gap-3">
              <label className="relative min-w-60 flex-1">
                <span className="sr-only">Search runbooks</span>
                <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-400" aria-hidden />
                <input
                  type="search"
                  value={q}
                  onChange={(e) => setQ(e.target.value)}
                  placeholder="Search by name, folder, description or tag"
                  className="w-full rounded-lg border border-ink-200 bg-white py-2 pr-3 pl-9 text-sm placeholder:text-ink-400 focus:border-signal-500 focus:outline-none dark:border-ink-800 dark:bg-ink-900"
                />
              </label>
              {tags.length > 0 && (
                <div className="flex flex-wrap gap-1.5" role="group" aria-label="Filter by tag">
                  {tags.map((t) => (
                    <button
                      key={t}
                      type="button"
                      aria-pressed={tag === t}
                      onClick={() => setTag(tag === t ? '' : t)}
                      className={`rounded-full border px-3 py-1 text-xs font-medium transition-colors ${
                        tag === t
                          ? 'border-signal-500 bg-signal-500/10 text-signal-700 dark:text-signal-400'
                          : 'border-ink-200 text-ink-600 hover:border-ink-300 dark:border-ink-800 dark:text-ink-400 dark:hover:border-ink-700'
                      }`}
                    >
                      {t}
                    </button>
                  ))}
                </div>
              )}
            </div>

            {shown.length === 0 ? (
              <Empty title="No runbook matches">Try another word, or clear the tag filter.</Empty>
            ) : many && !project ? (
              <div className="space-y-8">
                {projectList
                  .map((p) => ({ p, items: shown.filter((rb) => rb.namespace === p.namespace) }))
                  .filter(({ items }) => items.length > 0)
                  .map(({ p, items }) => (
                    <section key={p.namespace} aria-labelledby={`project-${p.namespace}`}>
                      <h2 id={`project-${p.namespace}`} className="mb-2 flex items-baseline gap-2">
                        <button
                          type="button"
                          onClick={() => go({ project: p.namespace })}
                          className="font-semibold text-ink-900 hover:underline dark:text-ink-50"
                        >
                          {p.name}
                        </button>
                        {p.name !== p.namespace && <span className="font-mono text-xs text-ink-400">{p.namespace}</span>}
                      </h2>
                      <RunbookList runbooks={items} folder="" />
                    </section>
                  ))}
              </div>
            ) : (
              <RunbookList runbooks={shown} folder={folder} />
            )}
          </div>
        </div>
      )}
    </>
  );
}
