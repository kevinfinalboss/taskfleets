import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Pause, Play } from 'lucide-react';
import { Link } from 'react-router';
import { api } from '../api';
import { absolute, relative, until } from '../format';
import type { ScheduleSummary } from '../types';
import { ErrorNote } from './ui';

function Toggle({ s }: { s: ScheduleSummary }) {
  const qc = useQueryClient();
  const toggle = useMutation({
    mutationFn: () => api.setSuspended(s.namespace, s.name, !s.suspended),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['schedules'] });
      qc.invalidateQueries({ queryKey: ['runbook', s.namespace, s.runbook] });
    },
  });
  const Icon = s.suspended ? Play : Pause;
  return (
    <>
      <button
        type="button"
        onClick={() => toggle.mutate()}
        disabled={toggle.isPending}
        className="inline-flex items-center gap-1.5 rounded-lg border border-ink-200 px-2.5 py-1 text-xs font-medium text-ink-700 hover:bg-ink-50 disabled:opacity-50 dark:border-ink-700 dark:text-ink-200 dark:hover:bg-ink-800"
      >
        <Icon className="size-3.5" aria-hidden />
        {s.suspended ? 'Resume' : 'Pause'}
        <span className="sr-only"> {s.name}</span>
      </button>
      {toggle.error && (
        <div className="mt-2 text-left">
          <ErrorNote error={toggle.error} />
        </div>
      )}
    </>
  );
}

export function ScheduleList({ schedules, showRunbook = true }: { schedules: ScheduleSummary[]; showRunbook?: boolean }) {
  return (
    <div className="overflow-x-auto rounded-xl border border-ink-200 bg-white dark:border-ink-800 dark:bg-ink-900">
      <table className="w-full text-left text-sm">
        <thead className="border-b border-ink-100 text-xs text-ink-500 dark:border-ink-800 dark:text-ink-400">
          <tr>
            <th className="px-5 py-2.5 font-medium">Schedule</th>
            {showRunbook && <th className="px-3 py-2.5 font-medium">Runbook</th>}
            <th className="px-3 py-2.5 font-medium">When</th>
            <th className="px-3 py-2.5 font-medium">Next</th>
            <th className="px-3 py-2.5 font-medium">Last</th>
            <th className="px-5 py-2.5 font-medium">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-ink-100 dark:divide-ink-800">
          {schedules.map((s) => (
            <tr key={`${s.namespace}/${s.name}`} className={s.suspended ? 'text-ink-400 dark:text-ink-500' : ''}>
              <td className="px-5 py-3 align-top">
                <div className="font-medium text-ink-800 dark:text-ink-100">{s.name}</div>
                {s.message && <div className="mt-0.5 max-w-xs text-xs text-amber-700 dark:text-amber-400">{s.message}</div>}
              </td>
              {showRunbook && (
                <td className="px-3 py-3 align-top">
                  <Link to={`/runbooks/${s.namespace}/${s.runbook}`} className="text-ink-600 hover:underline dark:text-ink-300">
                    {s.runbook}
                  </Link>
                </td>
              )}
              <td className="px-3 py-3 align-top">
                <code className="font-mono text-[13px] text-ink-800 dark:text-ink-100">{s.cron}</code>
                <div className="text-xs text-ink-400">{s.timeZone}</div>
              </td>
              <td className="px-3 py-3 align-top whitespace-nowrap text-ink-600 dark:text-ink-300" title={absolute(s.nextScheduleTime)}>
                {s.suspended ? 'Paused' : until(s.nextScheduleTime)}
              </td>
              <td className="px-3 py-3 align-top whitespace-nowrap text-ink-500 dark:text-ink-400">
                {s.lastRunName ? (
                  <Link to={`/runs/${s.namespace}/${s.lastRunName}`} className="hover:underline" title={absolute(s.lastScheduleTime)}>
                    {relative(s.lastScheduleTime)}
                  </Link>
                ) : (
                  'Never'
                )}
              </td>
              <td className="px-5 py-3 text-right align-top">{s.canManage && <Toggle s={s} />}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
