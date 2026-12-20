import { CircleCheck, CircleDashed, CircleMinus, CircleX, CornerDownRight, LoaderCircle, RotateCcw } from 'lucide-react';
import { Link } from 'react-router';
import { duration } from '../format';
import type { EnvVar, Step, StepPhase, StepStatus } from '../types';

const whenLabel = { OnSuccess: '', OnFailure: 'only if a step before failed', Always: 'always' } as const;

function Code({ children }: { children: string }) {
  return (
    <pre className="mt-2 max-h-60 overflow-auto rounded-lg bg-ink-900 p-3 font-mono text-[12.5px] leading-relaxed text-ink-100 dark:bg-ink-950 dark:ring-1 dark:ring-ink-800">
      {children}
    </pre>
  );
}

/** The steps a runbook runs, in order, as its page shows them. */
export function StepPlan({ ns, steps }: { ns: string; steps: Step[] }) {
  return (
    <ol className="space-y-2">
      {steps.map((s, i) => {
        const notes = [
          s.when && whenLabel[s.when],
          s.continueOnError && 'failure does not stop the run',
          s.retries ? `${s.retries} ${s.retries === 1 ? 'retry' : 'retries'}` : '',
          s.image && `image ${s.image}`,
          s.serviceAccountName && `as ${s.serviceAccountName}`,
        ].filter(Boolean);
        return (
          <li key={s.name} className="rounded-lg border border-ink-200 bg-white px-4 py-3 dark:border-ink-800 dark:bg-ink-900">
            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm">
              <span className="text-xs text-ink-400 tabular-nums">{i + 1}</span>
              <span className="font-mono font-medium text-ink-900 dark:text-ink-50">{s.name}</span>
              {s.runbook && (
                <span className="inline-flex items-center gap-1 text-ink-600 dark:text-ink-300">
                  <CornerDownRight className="size-3.5" aria-hidden />
                  runs{' '}
                  <Link to={`/runbooks/${ns}/${s.runbook}`} className="font-medium hover:underline">
                    {s.runbook}
                  </Link>
                </span>
              )}
              {notes.length > 0 && <span className="text-xs text-ink-500 dark:text-ink-400">{notes.join(' · ')}</span>}
            </div>
            {s.runbook && s.params && Object.keys(s.params).length > 0 && (
              <ul className="mt-2 flex flex-wrap gap-1.5 font-mono text-xs">
                {Object.entries(s.params).map(([k, v]) => (
                  <li key={k} className="rounded bg-ink-100 px-1.5 py-0.5 text-ink-700 dark:bg-ink-800 dark:text-ink-200">
                    {k}={v}
                  </li>
                ))}
              </ul>
            )}
            {(s.script || s.command) && (
              <details className="group mt-1">
                <summary className="cursor-pointer text-xs text-ink-500 select-none hover:text-ink-800 dark:text-ink-400 dark:hover:text-ink-100">
                  {s.script ? 'Script' : 'Command'}
                </summary>
                <Code>{s.script ?? s.command!.join(' ')}</Code>
              </details>
            )}
          </li>
        );
      })}
    </ol>
  );
}

/** The variables a runbook sets; secret ones name their source only. */
export function EnvList({ env }: { env: EnvVar[] }) {
  return (
    <ul className="flex flex-wrap gap-1.5 font-mono text-xs">
      {env.map((e) => (
        <li key={e.name} className="inline-flex overflow-hidden rounded-md border border-ink-200 dark:border-ink-800">
          <span className="bg-ink-100 px-2 py-0.5 text-ink-500 dark:bg-ink-850 dark:text-ink-400">{e.name}</span>
          <span className="px-2 py-0.5 text-ink-800 dark:text-ink-100">
            {e.secret ? <span className="text-amber-700 dark:text-amber-400">secret {e.secret.name}/{e.secret.key}</span> : e.value}
          </span>
        </li>
      ))}
    </ul>
  );
}

const phaseIcon: Record<StepPhase, { icon: typeof CircleCheck; className: string; label: string }> = {
  Pending: { icon: CircleDashed, className: 'text-ink-400', label: 'Waiting' },
  Running: { icon: LoaderCircle, className: 'text-signal-500 animate-spin motion-reduce:animate-none', label: 'Running' },
  Succeeded: { icon: CircleCheck, className: 'text-emerald-500', label: 'Succeeded' },
  Failed: { icon: CircleX, className: 'text-rose-500', label: 'Failed' },
  Skipped: { icon: CircleMinus, className: 'text-ink-300 dark:text-ink-600', label: 'Skipped' },
};

/** How each step of a run went; picking one filters the logs to it. */
export function StepTimeline({
  ns,
  steps,
  selected,
  onSelect,
}: {
  ns: string;
  steps: StepStatus[];
  selected: string;
  onSelect: (step: string) => void;
}) {
  return (
    <ol className="divide-y divide-ink-100 overflow-hidden rounded-xl border border-ink-200 bg-white dark:divide-ink-800 dark:border-ink-800 dark:bg-ink-900">
      {steps.map((s) => {
        const phase = s.phase ?? 'Pending';
        const { icon: Icon, className, label } = phaseIcon[phase];
        const outputs = Object.entries(s.outputs ?? {});
        const active = selected === s.name;
        const hasLogs = !!s.podName || !!s.jobName;
        return (
          <li key={s.name} className={active ? 'bg-signal-500/6' : ''}>
            <div className="flex items-start gap-3 px-4 py-3">
              <Icon className={`mt-0.5 size-4 shrink-0 ${className}`} aria-label={label} role="img" />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-sm">
                  <span className={`font-mono font-medium ${phase === 'Skipped' ? 'text-ink-400' : 'text-ink-900 dark:text-ink-50'}`}>
                    {s.name}
                  </span>
                  {s.startTime && (
                    <span className="text-xs text-ink-500 tabular-nums dark:text-ink-400">{duration(s.startTime, s.completionTime)}</span>
                  )}
                  {(s.attempts ?? 0) > 1 && (
                    <span className="inline-flex items-center gap-1 text-xs text-amber-700 dark:text-amber-400">
                      <RotateCcw className="size-3" aria-hidden /> {s.attempts} attempts
                    </span>
                  )}
                  {s.runName && (
                    <Link to={`/runs/${ns}/${s.runName}`} className="text-xs font-medium text-signal-700 hover:underline dark:text-signal-400">
                      run {s.runName}
                    </Link>
                  )}
                </div>
                {s.message && phase !== 'Succeeded' && (
                  <p className={`mt-0.5 text-xs ${phase === 'Failed' ? 'text-rose-700 dark:text-rose-300' : 'text-ink-500 dark:text-ink-400'}`}>
                    {s.message}
                  </p>
                )}
                {outputs.length > 0 && (
                  <ul className="mt-1.5 flex flex-wrap gap-1.5 font-mono text-xs" aria-label={`Outputs of ${s.name}`}>
                    {outputs.map(([k, v]) => (
                      <li key={k} className="rounded bg-ink-100 px-1.5 py-0.5 text-ink-700 dark:bg-ink-800 dark:text-ink-200">
                        {k}={v}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
              {hasLogs && steps.length > 1 && (
                <button
                  type="button"
                  onClick={() => onSelect(active ? '' : s.name)}
                  aria-pressed={active}
                  className="shrink-0 rounded-md px-2 py-1 text-xs font-medium text-ink-600 hover:bg-ink-100 dark:text-ink-300 dark:hover:bg-ink-800"
                >
                  {active ? 'All logs' : 'Logs'}
                </button>
              )}
            </div>
          </li>
        );
      })}
    </ol>
  );
}
