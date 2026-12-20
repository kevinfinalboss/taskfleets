import { CircleCheck, CircleDashed, CircleSlash, CircleX, Hand, LoaderCircle } from 'lucide-react';
import type { Phase } from '../types';

const styles: Record<Phase, string> = {
  Pending: 'text-ink-500 bg-ink-100 dark:text-ink-300 dark:bg-ink-800',
  AwaitingApproval: 'text-amber-700 bg-amber-500/12 dark:text-amber-400 dark:bg-amber-500/12',
  Running: 'text-signal-700 bg-signal-500/12 dark:text-signal-400 dark:bg-signal-500/15',
  Succeeded: 'text-emerald-700 bg-emerald-500/12 dark:text-emerald-400 dark:bg-emerald-500/12',
  Failed: 'text-rose-700 bg-rose-500/12 dark:text-rose-400 dark:bg-rose-500/12',
};

const icons = {
  Pending: CircleDashed,
  AwaitingApproval: Hand,
  Running: LoaderCircle,
  Succeeded: CircleCheck,
  Failed: CircleX,
} as const;

export function PhaseBadge({ phase, reason }: { phase: Phase; reason?: string }) {
  const stopped = phase === 'Failed' && (reason === 'Cancelled' || reason === 'Rejected');
  const Icon = stopped ? CircleSlash : icons[phase];
  const label = phase === 'Failed' && reason ? reasonLabel(reason) : phase === 'AwaitingApproval' ? 'Needs approval' : phase;
  const style = stopped ? styles.Pending : styles[phase];
  return (
    <span className={`inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium whitespace-nowrap ${style}`}>
      <Icon className={`size-3.5 ${phase === 'Running' ? 'animate-spin motion-reduce:animate-none' : ''}`} aria-hidden />
      {label}
    </span>
  );
}

export function reasonLabel(reason: string): string {
  switch (reason) {
    case 'ExitCode':
      return 'Failed';
    case 'Timeout':
      return 'Timed out';
    case 'InvalidParams':
      return 'Invalid params';
    case 'RunbookNotFound':
      return 'No runbook';
    case 'PodFailed':
      return 'Pod failed';
    case 'Cancelled':
      return 'Cancelled';
    case 'Rejected':
      return 'Rejected';
    case 'StepFailed':
      return 'Step failed';
    case 'TooDeep':
      return 'Too deep';
    default:
      return reason;
  }
}

/** A small dot for dense lists, with the phase as its accessible name. */
export function PhaseDot({ phase }: { phase?: Phase }) {
  const color = {
    Pending: 'bg-ink-300 dark:bg-ink-600',
    AwaitingApproval: 'bg-amber-500',
    Running: 'bg-signal-500 animate-pulse motion-reduce:animate-none',
    Succeeded: 'bg-emerald-500',
    Failed: 'bg-rose-500',
  };
  if (!phase) return <span className="inline-block size-2 rounded-full border border-ink-300 dark:border-ink-600" title="Never run" />;
  return <span className={`inline-block size-2 rounded-full ${color[phase]}`} title={phase} role="img" aria-label={phase === 'AwaitingApproval' ? 'Needs approval' : phase} />;
}
