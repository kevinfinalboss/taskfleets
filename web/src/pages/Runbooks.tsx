import { useQuery } from '@tanstack/react-query';
import { Search } from 'lucide-react';
import { useMemo, useState } from 'react';
import { Link } from 'react-router';
import { api } from '../api';
import { PhaseDot } from '../components/PhaseBadge';
import { Empty, ErrorNote, Loading, PageHeader, Tag } from '../components/ui';
import type { RunbookSummary } from '../types';

function matches(rb: RunbookSummary, q: string, tag: string) {
  if (tag && !rb.tags.includes(tag)) return false;
  if (!q) return true;
  const hay = `${rb.name} ${rb.namespace} ${rb.description} ${rb.tags.join(' ')}`.toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .every((w) => hay.includes(w));
}

export function Runbooks() {
  const runbooks = useQuery({ queryKey: ['runbooks'], queryFn: api.runbooks, refetchInterval: 10_000 });
  const [q, setQ] = useState('');
  const [tag, setTag] = useState('');

  const tags = useMemo(() => [...new Set(runbooks.data?.flatMap((r) => r.tags) ?? [])].sort(), [runbooks.data]);
  const shown = runbooks.data?.filter((rb) => matches(rb, q, tag)) ?? [];
  const namespaces = new Set(runbooks.data?.map((r) => r.namespace));

  return (
    <>
      <PageHeader title="Runbooks" />
      {runbooks.isPending && <Loading />}
      {runbooks.error && <ErrorNote error={runbooks.error} />}
      {runbooks.data && runbooks.data.length === 0 && (
        <Empty title="No runbooks yet">
          Runbooks are Kubernetes objects. Apply one with <code className="font-mono text-xs">kubectl apply -f</code> and it
          shows up here.
        </Empty>
      )}
      {runbooks.data && runbooks.data.length > 0 && (
        <>
          <div className="mb-5 flex flex-wrap items-center gap-3">
            <label className="relative min-w-60 flex-1">
              <span className="sr-only">Search runbooks</span>
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-400" aria-hidden />
              <input
                type="search"
                value={q}
                onChange={(e) => setQ(e.target.value)}
                placeholder="Search by name, description or tag"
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
          ) : (
            <ul className="divide-y divide-ink-100 overflow-hidden rounded-xl border border-ink-200 bg-white dark:divide-ink-800 dark:border-ink-800 dark:bg-ink-900">
              {shown.map((rb) => (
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
                        <span className="font-medium text-ink-900 group-hover:text-signal-700 dark:text-ink-50 dark:group-hover:text-signal-400">
                          {rb.name}
                        </span>
                        {namespaces.size > 1 && <span className="text-xs text-ink-400">{rb.namespace}</span>}
                      </span>
                      {rb.description && (
                        <span className="mt-0.5 block text-sm text-ink-500 dark:text-ink-400">{rb.description}</span>
                      )}
                    </span>
                    <span className="hidden shrink-0 flex-wrap justify-end gap-1.5 sm:flex">
                      {rb.tags.map((t) => (
                        <Tag key={t}>{t}</Tag>
                      ))}
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </>
  );
}
