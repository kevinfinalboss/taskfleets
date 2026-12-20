import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { api } from '../api';
import { Button, ErrorNote } from '../components/ui';

export function Login() {
  const navigate = useNavigate();
  const location = useLocation();
  const qc = useQueryClient();
  const [username, setUsername] = useState('admin');
  const [password, setPassword] = useState('');
  const login = useMutation({
    mutationFn: () => api.login(username, password),
    onSuccess: (me) => {
      qc.setQueryData(['me'], me);
      const from = (location.state as { from?: string } | null)?.from;
      navigate(from && from !== '/login' ? from : '/', { replace: true });
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    login.mutate();
  };

  const field =
    'mt-1.5 block w-full rounded-lg border border-ink-200 bg-white px-3 py-2 text-sm text-ink-900 placeholder:text-ink-400 focus:border-signal-500 focus:outline-none dark:border-ink-700 dark:bg-ink-900 dark:text-ink-50';

  return (
    <div className="grid min-h-dvh place-items-center px-5">
      <form onSubmit={submit} className="w-full max-w-sm">
        <svg viewBox="0 0 32 32" className="mb-6 size-10" aria-hidden>
          <rect width="32" height="32" rx="7" className="fill-ink-900 dark:fill-ink-100" />
          <path d="M8 11h16M8 16h11M8 21h7" strokeWidth="2.6" strokeLinecap="round" className="stroke-ink-50 dark:stroke-ink-900" />
          <circle cx="23" cy="21" r="3" className="fill-signal-500" />
        </svg>
        <h1 className="text-xl font-semibold tracking-tight text-ink-900 dark:text-ink-50">Log in to taskfleets</h1>
        <p className="mt-1 text-sm text-ink-500 dark:text-ink-400">Run your team's runbooks on Kubernetes.</p>
        <div className="mt-8 space-y-4">
          <label className="block text-sm font-medium text-ink-700 dark:text-ink-300">
            Username
            <input className={field} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required />
          </label>
          <label className="block text-sm font-medium text-ink-700 dark:text-ink-300">
            Password
            <input
              className={field}
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
              autoFocus
              required
            />
          </label>
          {login.error && <ErrorNote error={login.error} />}
          <Button variant="primary" type="submit" className="w-full" disabled={login.isPending}>
            {login.isPending ? 'Logging in…' : 'Log in'}
          </Button>
        </div>
      </form>
    </div>
  );
}
