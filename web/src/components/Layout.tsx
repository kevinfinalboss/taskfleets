import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { BookOpen, CalendarClock, Hand, History, KeyRound, LogOut, Moon, ScrollText, Sun, Webhook } from 'lucide-react';
import { Link, Navigate, NavLink, Outlet, useLocation } from 'react-router';
import { api, ApiError } from '../api';
import { SessionContext } from '../session';
import { useTheme } from '../theme';
import { Loading } from './ui';

function Logo() {
  return (
    <svg viewBox="0 0 32 32" className="size-7" aria-hidden>
      <rect width="32" height="32" rx="7" className="fill-ink-900 dark:fill-ink-100" />
      <path d="M8 11h16M8 16h11M8 21h7" strokeWidth="2.6" strokeLinecap="round" className="stroke-ink-50 dark:stroke-ink-900" />
      <circle cx="23" cy="21" r="3" className="fill-signal-500" />
    </svg>
  );
}

const nav = [
  { to: '/', label: 'Runbooks', icon: BookOpen, end: true },
  { to: '/runs', label: 'Runs', icon: History, end: false },
  { to: '/approvals', label: 'Approvals', icon: Hand, end: false },
  { to: '/schedules', label: 'Schedules', icon: CalendarClock, end: false },
  { to: '/webhooks', label: 'Webhooks', icon: Webhook, end: false },
  { to: '/audit', label: 'Audit', icon: ScrollText, end: false, adminOnly: true },
];

export function Layout() {
  const location = useLocation();
  const qc = useQueryClient();
  const { theme, toggle } = useTheme();
  const me = useQuery({ queryKey: ['me'], queryFn: api.me, retry: false, staleTime: 60_000 });
  const approvals = useQuery({
    queryKey: ['approvals'],
    queryFn: api.approvals,
    enabled: me.isSuccess,
    refetchInterval: 10_000,
  });
  const waiting = approvals.data?.filter((a) => a.canApprove).length ?? 0;
  const logout = useMutation({
    mutationFn: api.logout,
    onSuccess: () => qc.clear(),
  });

  if (me.isPending) {
    return (
      <div className="mx-auto max-w-7xl p-10">
        <Loading />
      </div>
    );
  }
  if (me.error) {
    if (me.error instanceof ApiError && me.error.status === 401) {
      return <Navigate to="/login" replace state={{ from: location.pathname }} />;
    }
    return <div className="p-10 text-rose-600">Could not reach taskfleets: {me.error.message}</div>;
  }

  return (
    <SessionContext.Provider value={me.data}>
      <div className="min-h-dvh md:grid md:grid-cols-[15rem_1fr]">
        <aside className="flex items-center gap-2 border-b sm:gap-4 border-ink-200 bg-white px-4 py-3 md:sticky md:top-0 md:h-dvh md:flex-col md:items-stretch md:border-r md:border-b-0 md:px-4 md:py-6 dark:border-ink-800 dark:bg-ink-900">
          <a href="/" className="flex items-center gap-2.5 md:mb-8 md:px-2">
            <Logo />
            <span className="hidden text-[15px] font-semibold tracking-tight text-ink-900 sm:inline dark:text-ink-50">taskfleets</span>
          </a>
          <nav className="flex gap-1 md:flex-col" aria-label="Main">
            {nav.filter((n) => !n.adminOnly || me.data.audit).map(({ to, label, icon: Icon, end }) => (
              <NavLink
                key={to}
                to={to}
                end={end}
                className={({ isActive }) =>
                  `flex items-center gap-2.5 rounded-lg px-2.5 py-2 text-sm font-medium transition-colors ${
                    isActive
                      ? 'bg-ink-100 text-ink-900 dark:bg-ink-800 dark:text-ink-50'
                      : 'text-ink-500 hover:bg-ink-50 hover:text-ink-800 dark:text-ink-400 dark:hover:bg-ink-850 dark:hover:text-ink-100'
                  }`
                }
              >
                <Icon className="size-4" aria-hidden />
                <span className={to === '/approvals' || to === '/schedules' || to === '/webhooks' ? 'hidden sm:inline' : ''}>{label}</span>
                {to === '/approvals' && waiting > 0 && (
                  <span className="ml-auto rounded-full bg-amber-500 px-1.5 text-[11px] leading-[18px] font-semibold text-white tabular-nums dark:text-ink-950">
                    {waiting}
                    <span className="sr-only"> waiting for you</span>
                  </span>
                )}
              </NavLink>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-1 md:mt-auto md:ml-0 md:border-t md:border-ink-100 md:pt-4 dark:md:border-ink-800">
            <span className="hidden truncate px-2 text-sm text-ink-500 md:block md:flex-1 dark:text-ink-400" title="Signed in as">
              {me.data.user}
              <span className="block text-xs text-ink-400 dark:text-ink-500">{me.data.role === 'none' ? 'per project' : me.data.role}</span>
            </span>
            {me.data.tokens && (
              <Link
                to="/tokens"
                className="rounded-lg p-2 text-ink-500 hover:bg-ink-100 hover:text-ink-900 dark:text-ink-400 dark:hover:bg-ink-800 dark:hover:text-ink-50"
                aria-label="API tokens"
                title="API tokens"
              >
                <KeyRound className="size-4" />
              </Link>
            )}
            <button
              type="button"
              onClick={toggle}
              className="rounded-lg p-2 text-ink-500 hover:bg-ink-100 hover:text-ink-900 dark:text-ink-400 dark:hover:bg-ink-800 dark:hover:text-ink-50"
              aria-label={theme === 'dark' ? 'Use light theme' : 'Use dark theme'}
              title={theme === 'dark' ? 'Light theme' : 'Dark theme'}
            >
              {theme === 'dark' ? <Sun className="size-4" /> : <Moon className="size-4" />}
            </button>
            {!me.data.demo && (
              <button
                type="button"
                onClick={() => logout.mutate()}
                className="rounded-lg p-2 text-ink-500 hover:bg-ink-100 hover:text-ink-900 dark:text-ink-400 dark:hover:bg-ink-800 dark:hover:text-ink-50"
                aria-label="Log out"
                title="Log out"
              >
                <LogOut className="size-4" />
              </button>
            )}
          </div>
        </aside>
        <div className="min-w-0">
          {me.data.demo && (
            <div className="border-b border-signal-500/20 bg-signal-500/8 px-6 py-2 text-center text-sm text-signal-700 md:px-10 dark:text-signal-400">
              This is a demo. Runs are simulated and nothing is executed.
            </div>
          )}
          <main className="mx-auto max-w-7xl px-5 py-8 md:px-10 md:py-12">
            <Outlet />
          </main>
        </div>
      </div>
    </SessionContext.Provider>
  );
}
