import { Play } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import type { Param } from '../types';
import { Button, ErrorNote } from './ui';

function initial(params: Param[], values?: Record<string, string>): Record<string, string> {
  return Object.fromEntries(params.map((p) => [p.name, values?.[p.name] ?? p.default ?? (p.type === 'boolean' ? 'false' : '')]));
}

/** Mirrors internal/params so most mistakes show up before the request. */
export function problem(p: Param, v: string): string | null {
  if (v === '') return p.required ? 'Required' : null;
  switch (p.type ?? 'string') {
    case 'number':
      return Number.isFinite(Number(v)) ? null : 'Enter a number';
    case 'choice':
      return p.choices?.includes(v) ? null : `Choose one of ${p.choices?.join(', ')}`;
    case 'string':
      if (p.pattern) {
        try {
          // Go's RE2 and JS regexes agree on the patterns people write here
          if (!new RegExp(p.pattern).test(v)) return `Must match ${p.pattern}`;
        } catch {
          return null;
        }
      }
      return null;
    default:
      return null;
  }
}

const field =
  'block w-full rounded-lg border bg-white px-3 py-2 text-sm text-ink-900 placeholder:text-ink-400 focus:outline-none dark:bg-ink-950 dark:text-ink-50';

export function ParamForm({
  params,
  onSubmit,
  pending,
  error,
}: {
  params: Param[];
  /** values are plain params; secrets go to a Secret, never into the run. */
  onSubmit: (values: Record<string, string>, secrets: Record<string, string>) => void;
  pending: boolean;
  error: unknown;
}) {
  const [values, setValues] = useState(() => initial(params));
  const [touched, setTouched] = useState(false);
  const problems = Object.fromEntries(params.map((p) => [p.name, problem(p, values[p.name] ?? '')]));
  const valid = Object.values(problems).every((x) => x === null);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (!valid) return;
    // send only what was filled in: the server applies the defaults
    const secret = new Set(params.filter((p) => p.type === 'secret').map((p) => p.name));
    const filled = Object.entries(values).filter(([, v]) => v !== '');
    onSubmit(
      Object.fromEntries(filled.filter(([k]) => !secret.has(k))),
      Object.fromEntries(filled.filter(([k]) => secret.has(k))),
    );
  };

  const set = (name: string, v: string) => setValues((s) => ({ ...s, [name]: v }));

  return (
    <form onSubmit={submit} noValidate className="space-y-5">
      {params.length === 0 && <p className="text-sm text-ink-500 dark:text-ink-400">This runbook takes no parameters.</p>}
      {params.map((p) => {
        const id = `param-${p.name}`;
        const err = touched ? problems[p.name] : null;
        const border = err
          ? 'border-rose-500 focus:border-rose-500'
          : 'border-ink-200 focus:border-signal-500 dark:border-ink-700';
        const hint =
          p.description ||
          (p.type === 'secret' ? 'Hidden in the logs and kept out of the run; not saved for reruns.' : p.pattern ? `Matches ${p.pattern}` : '');
        const describedBy = [hint && `${id}-hint`, err && `${id}-err`].filter(Boolean).join(' ') || undefined;
        return (
          <div key={p.name}>
            {p.type === 'boolean' ? (
              <label className="flex items-center gap-2.5 text-sm font-medium text-ink-800 dark:text-ink-100">
                <input
                  id={id}
                  type="checkbox"
                  checked={values[p.name] === 'true'}
                  onChange={(e) => set(p.name, e.target.checked ? 'true' : 'false')}
                  className="size-4 rounded border-ink-300 accent-signal-600"
                  aria-describedby={describedBy}
                />
                <span className="font-mono">{p.name}</span>
              </label>
            ) : (
              <>
                <label htmlFor={id} className="mb-1.5 flex items-baseline gap-2 text-sm font-medium text-ink-800 dark:text-ink-100">
                  <span className="font-mono">{p.name}</span>
                  {p.type === 'secret' && <span className="text-xs font-normal text-amber-600 dark:text-amber-400">secret</span>}
                  {p.required && <span className="text-xs font-normal text-ink-400">required</span>}
                </label>
                {p.type === 'choice' ? (
                  <select
                    id={id}
                    value={values[p.name]}
                    onChange={(e) => set(p.name, e.target.value)}
                    className={`${field} ${border}`}
                    aria-invalid={!!err}
                    aria-describedby={describedBy}
                  >
                    {!p.default && <option value="">Choose…</option>}
                    {p.choices?.map((c) => (
                      <option key={c} value={c}>
                        {c}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    id={id}
                    type={p.type === 'secret' ? 'password' : 'text'}
                    inputMode={p.type === 'number' ? 'decimal' : undefined}
                    value={values[p.name]}
                    onChange={(e) => set(p.name, e.target.value)}
                    placeholder={p.default}
                    className={`${field} ${border}`}
                    aria-invalid={!!err}
                    aria-describedby={describedBy}
                    autoComplete={p.type === 'secret' ? 'new-password' : 'off'}
                    spellCheck={false}
                  />
                )}
              </>
            )}
            {hint && (
              <p id={`${id}-hint`} className="mt-1.5 text-xs text-ink-500 dark:text-ink-400">
                {hint}
              </p>
            )}
            {err && (
              <p id={`${id}-err`} className="mt-1 text-xs font-medium text-rose-600 dark:text-rose-400">
                {err}
              </p>
            )}
          </div>
        );
      })}
      {error != null && <ErrorNote error={error} />}
      <Button variant="primary" type="submit" disabled={pending} className="w-full sm:w-auto">
        <Play className="size-4" aria-hidden />
        {pending ? 'Starting…' : 'Run'}
      </Button>
    </form>
  );
}
