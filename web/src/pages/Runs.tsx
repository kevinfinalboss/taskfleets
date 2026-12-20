import { useQuery } from '@tanstack/react-query';
import { useSearchParams } from 'react-router';
import { api } from '../api';
import { RunTable } from '../components/RunTable';
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui';

const phases = ['', 'AwaitingApproval', 'Running', 'Succeeded', 'Failed'] as const;

export function Runs() {
  const [search, setSearch] = useSearchParams();
  const phase = search.get('phase') ?? '';
  const runs = useQuery({
    queryKey: ['runs', phase],
    queryFn: () => api.runs({ phase }),
    refetchInterval: 3_000,
  });

  return (
    <>
      <PageHeader title="Runs">
        <div className="flex rounded-lg border border-ink-200 bg-white p-0.5 dark:border-ink-800 dark:bg-ink-900" role="group" aria-label="Filter by status">
          {phases.map((p) => (
            <button
              key={p || 'all'}
              type="button"
              aria-pressed={phase === p}
              onClick={() => setSearch(p ? { phase: p } : {}, { replace: true })}
              className={`rounded-md px-3 py-1 text-xs font-medium transition-colors ${
                phase === p
                  ? 'bg-ink-900 text-white dark:bg-ink-100 dark:text-ink-900'
                  : 'text-ink-500 hover:text-ink-900 dark:text-ink-400 dark:hover:text-ink-50'
              }`}
            >
              {p === 'AwaitingApproval' ? 'Needs approval' : p || 'All'}
            </button>
          ))}
        </div>
      </PageHeader>
      {runs.isPending && <Loading />}
      {runs.error && <ErrorNote error={runs.error} />}
      {runs.data && runs.data.length === 0 && (
        <Empty title={phase === 'AwaitingApproval' ? 'Nothing waiting for approval' : phase ? `No ${phase.toLowerCase()} runs` : 'No runs yet'}>
          {phase ? 'Runs show up here as they reach this status.' : 'Open a runbook and run it to see it here.'}
        </Empty>
      )}
      {runs.data && runs.data.length > 0 && <RunTable runs={runs.data} />}
    </>
  );
}
