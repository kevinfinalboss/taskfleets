import { useMutation, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, ExternalLink, GitBranch, GitPullRequest, RefreshCw } from 'lucide-react';
import { useState } from 'react';
import { api } from '../api';
import { absolute, relative } from '../format';
import type { Project } from '../types';
import { Button } from './ui';

function repoName(url: string) {
  return url.replace(/^https:\/\/github\.com\//, '').replace(/\/$/, '').replace(/\.git$/, '');
}

export function GitPanel({ project }: { project: Project }) {
  const g = project.git;
  const qc = useQueryClient();
  const [asked, setAsked] = useState(false);
  const sync = useMutation({
    mutationFn: () => api.syncProject(project.namespace),
    onSuccess: () => {
      setAsked(true);
      // the controller syncs in the background; look again shortly
      for (const ms of [2_000, 6_000]) {
        setTimeout(() => {
          qc.invalidateQueries({ queryKey: ['projects'] });
          qc.invalidateQueries({ queryKey: ['runbooks'] });
        }, ms);
      }
      setTimeout(() => setAsked(false), 6_000);
    },
  });
  if (!g) return null;
  const failing = Boolean(g.message);

  return (
    <section
      aria-label="Git sync"
      className={`mb-6 rounded-xl border bg-white px-4 py-3 text-sm dark:bg-ink-900 ${
        failing ? 'border-rose-500/40' : 'border-ink-200 dark:border-ink-800'
      }`}
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <a
          href={g.url}
          target="_blank"
          rel="noreferrer"
          className="flex items-center gap-1.5 font-medium text-ink-900 hover:underline dark:text-ink-50"
        >
          <GitBranch className="size-4 text-ink-400" aria-hidden />
          {repoName(g.url)}
          <span className="font-normal text-ink-400">
            {g.branch}
            {g.path ? ` · ${g.path}` : ''}
          </span>
        </a>
        <span className="text-ink-500 dark:text-ink-400">
          {g.suspended ? (
            'Sync paused'
          ) : g.lastSyncTime ? (
            <>
              Synced{' '}
              <time dateTime={g.lastSyncTime} title={absolute(g.lastSyncTime)}>
                {relative(g.lastSyncTime)}
              </time>
              {g.commit && (
                <>
                  {' '}
                  at <code className="font-mono text-xs">{g.commit.slice(0, 7)}</code>
                </>
              )}
            </>
          ) : (
            'Not synced yet'
          )}
        </span>
        <span className="ml-auto flex items-center gap-2">
          {!g.editable && (
            <span className="text-xs text-ink-400" title="Set github in the taskfleets config to edit synced runbooks from here">
              Read only here: edit in Git
            </span>
          )}
          {project.canSync && (
            <Button onClick={() => sync.mutate()} disabled={sync.isPending || asked || g.suspended} className="py-1.5">
              <RefreshCw className={`size-3.5 ${sync.isPending || asked ? 'animate-spin motion-reduce:animate-none' : ''}`} aria-hidden />
              {asked ? 'Syncing' : 'Sync now'}
            </Button>
          )}
        </span>
      </div>

      {sync.error && <p className="mt-2 text-rose-700 dark:text-rose-300">{sync.error.message}</p>}
      {failing && (
        <p role="alert" className="mt-2 flex gap-2 text-rose-700 dark:text-rose-300">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
          <span>
            The last sync failed: {g.message}. The runbooks below are from the last good sync.
          </span>
        </p>
      )}
      {g.problems.length > 0 && (
        <details className="mt-2">
          <summary className="cursor-pointer text-amber-700 dark:text-amber-300">
            {g.problems.length === 1 ? '1 file was skipped' : `${g.problems.length} files were skipped`}
          </summary>
          <ul className="mt-2 space-y-1 border-l-2 border-amber-500/40 pl-3">
            {g.problems.map((p) => (
              <li key={`${p.path}/${p.object ?? ''}`}>
                <code className="font-mono text-xs text-ink-700 dark:text-ink-200">{p.path}</code>
                {p.object && <span className="text-ink-400"> ({p.object})</span>}
                <span className="text-ink-600 dark:text-ink-300">: {p.message}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
      {g.pullRequests.length > 0 && (
        <div className="mt-3 border-t border-ink-100 pt-3 dark:border-ink-800">
          <h3 className="mb-1.5 text-[11px] font-semibold tracking-wider text-ink-400 uppercase">Waiting for review</h3>
          <ul className="space-y-1">
            {g.pullRequests.map((pr) => (
              <li key={pr.number}>
                <a href={pr.url} target="_blank" rel="noreferrer" className="group flex items-center gap-2 text-ink-700 dark:text-ink-200">
                  <GitPullRequest className="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden />
                  <span className="group-hover:underline">{pr.title}</span>
                  <span className="text-ink-400">
                    #{pr.number}
                    {pr.author ? ` by ${pr.author}` : ''}
                  </span>
                  <ExternalLink className="size-3 text-ink-400 opacity-0 group-hover:opacity-100" aria-hidden />
                </a>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}
