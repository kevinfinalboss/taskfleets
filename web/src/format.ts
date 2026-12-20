const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });

export function relative(iso?: string, now = Date.now()): string {
  if (!iso) return '—';
  // clocks drift: a time slightly in the future is just now
  const s = Math.min(0, Math.round((new Date(iso).getTime() - now) / 1000));
  const abs = Math.abs(s);
  if (abs < 45) return rtf.format(s, 'second');
  if (abs < 2700) return rtf.format(Math.round(s / 60), 'minute');
  if (abs < 64800) return rtf.format(Math.round(s / 3600), 'hour');
  return rtf.format(Math.round(s / 86400), 'day');
}

export function duration(start?: string, end?: string, now = Date.now()): string {
  if (!start) return '—';
  const ms = (end ? new Date(end).getTime() : now) - new Date(start).getTime();
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

export function absolute(iso?: string): string {
  return iso ? new Date(iso).toLocaleString() : '';
}

/** A time ahead of now, like the next run of a schedule. */
export function until(iso?: string, now = Date.now()): string {
  if (!iso) return '—';
  const s = Math.max(0, Math.round((new Date(iso).getTime() - now) / 1000));
  if (s < 45) return 'in a moment';
  if (s < 2700) return rtf.format(Math.round(s / 60), 'minute');
  if (s < 64800) return rtf.format(Math.round(s / 3600), 'hour');
  return rtf.format(Math.round(s / 86400), 'day');
}
