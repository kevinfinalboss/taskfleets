import { Link } from 'react-router';
import { duration, relative, absolute } from '../format';
import type { RunSummary } from '../types';
import { PhaseBadge } from './PhaseBadge';

export function RunTable({ runs, showRunbook = true }: { runs: RunSummary[]; showRunbook?: boolean }) {
  return (
    <div className="overflow-x-auto rounded-xl border border-ink-200 bg-white dark:border-ink-800 dark:bg-ink-900">
      <table className="w-full text-left text-sm">
        <thead className="border-b border-ink-100 text-xs text-ink-500 dark:border-ink-800 dark:text-ink-400">
          <tr>
            <th className="px-5 py-2.5 font-medium">Run</th>
            {showRunbook && <th className="px-3 py-2.5 font-medium">Runbook</th>}
            <th className="px-3 py-2.5 font-medium">Status</th>
            <th className="px-3 py-2.5 font-medium">Started by</th>
            <th className="px-3 py-2.5 font-medium">Took</th>
            <th className="px-5 py-2.5 text-right font-medium">When</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-ink-100 dark:divide-ink-800">
          {runs.map((r) => (
            <tr key={`${r.namespace}/${r.name}`} className="hover:bg-ink-50 dark:hover:bg-ink-850">
              <td className="px-5 py-3">
                <Link
                  to={`/runs/${r.namespace}/${r.name}`}
                  className="font-mono text-[13px] whitespace-nowrap text-ink-800 hover:text-signal-700 hover:underline dark:text-ink-100 dark:hover:text-signal-400"
                >
                  {r.name}
                </Link>
              </td>
              {showRunbook && (
                <td className="px-3 py-3">
                  <Link to={`/runbooks/${r.namespace}/${r.runbook}`} className="text-ink-600 hover:underline dark:text-ink-300">
                    {r.runbook}
                  </Link>
                </td>
              )}
              <td className="px-3 py-3">
                <PhaseBadge phase={r.phase} reason={r.reason} />
              </td>
              <td className="px-3 py-3 text-ink-600 dark:text-ink-300">{r.requestedBy || '—'}</td>
              <td className="px-3 py-3 text-ink-500 tabular-nums dark:text-ink-400">
                {duration(r.startTime, r.completionTime)}
              </td>
              <td className="px-5 py-3 text-right whitespace-nowrap text-ink-500 dark:text-ink-400" title={absolute(r.createdAt)}>
                {relative(r.createdAt)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
