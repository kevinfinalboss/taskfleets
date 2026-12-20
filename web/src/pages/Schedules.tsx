import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { ScheduleList } from '../components/ScheduleList';
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui';

export function Schedules() {
  const schedules = useQuery({ queryKey: ['schedules'], queryFn: api.schedules, refetchInterval: 15_000 });

  return (
    <>
      <PageHeader title="Schedules" />
      {schedules.isPending && <Loading />}
      {schedules.error && <ErrorNote error={schedules.error} />}
      {schedules.data?.length === 0 && (
        <Empty title="No schedules">
          Add a <code className="font-mono">Schedule</code> next to your runbooks to run one on a cron.
        </Empty>
      )}
      {schedules.data && schedules.data.length > 0 && <ScheduleList schedules={schedules.data} />}
    </>
  );
}
