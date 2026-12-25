'use client';

import { useEffect, useMemo, useState } from 'react';
import Link from 'next/link';
import type { Session } from '@/lib/types';

const PAGE_SIZE = 20;

function formatDate(ts: string): string {
  return new Date(ts).toLocaleString();
}

function formatDuration(start: string, end?: string): string {
  const endMs = end ? new Date(end).getTime() : Date.now();
  const secs = Math.max(0, Math.floor((endMs - new Date(start).getTime()) / 1000));
  const m = Math.floor(secs / 60);
  const s = secs % 60;
  return `${m}m ${s}s`;
}

function passRateColor(rate: number): string {
  if (rate >= 0.8) return 'text-green-400';
  if (rate >= 0.5) return 'text-yellow-400';
  return 'text-red-400';
}

export default function SessionsPage() {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [offset, setOffset] = useState(0);
  const [loadingMore, setLoadingMore] = useState(false);
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'running' | 'ended'>('all');

  async function fetchSessions(currentOffset: number, append: boolean): Promise<boolean> {
    try {
      const res = await fetch(`/api/v1/sessions?offset=${currentOffset}&limit=${PAGE_SIZE}`);
      if (!res.ok) throw new Error(`API error: ${res.status}`);
      const data: Session[] = await res.json();
      setSessions((prev) => (append ? [...prev, ...data] : data));
      setHasMore(data.length === PAGE_SIZE);
      setError(null);
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to fetch sessions');
      return false;
    }
  }

  useEffect(() => {
    setLoading(true);
    fetchSessions(0, false).finally(() => setLoading(false));
  }, []);

  async function handleLoadMore() {
    const nextOffset = offset + PAGE_SIZE;
    setLoadingMore(true);
    const ok = await fetchSessions(nextOffset, true);
    if (ok) {
      setOffset(nextOffset);
    }
    setLoadingMore(false);
  }

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return sessions.filter((s) => {
      if (statusFilter === 'running' && s.ended_at) return false;
      if (statusFilter === 'ended' && !s.ended_at) return false;
      if (!q) return true;
      const scope = s.scope || s.epic || '';
      return (
        s.repo.toLowerCase().includes(q) ||
        scope.toLowerCase().includes(q) ||
        (s.tracker ?? '').toLowerCase().includes(q) ||
        s.session_id.toLowerCase().includes(q)
      );
    });
  }, [sessions, query, statusFilter]);

  return (
    <div className="mx-auto max-w-6xl">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-3xl font-bold tracking-tight text-white">Sessions</h1>
          <p className="mt-1 text-sm text-gray-400">All recorded Ralph loop sessions.</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <input
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search repo, scope, tracker..."
            className="rounded border border-gray-700 bg-gray-800 px-3 py-1.5 text-sm text-gray-100 placeholder-gray-500 focus:border-indigo-500 focus:outline-none"
          />
          <select
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value as 'all' | 'running' | 'ended')}
            className="rounded border border-gray-700 bg-gray-800 px-3 py-1.5 text-sm text-gray-200 focus:border-indigo-500 focus:outline-none"
          >
            <option value="all">All statuses</option>
            <option value="running">Running</option>
            <option value="ended">Ended</option>
          </select>
        </div>
      </div>

      <div className="mt-8">
        {loading && <p className="text-sm text-gray-400">Loading...</p>}

        {error && (
          <div className="rounded-lg border border-red-800 bg-red-900/30 px-4 py-3">
            <p className="text-sm text-red-300">{error}</p>
          </div>
        )}

        {!loading && !error && filtered.length === 0 && (
          <div className="rounded-lg border border-gray-700 bg-gray-800 px-6 py-8 text-center">
            <p className="text-sm text-gray-400">No matching sessions found.</p>
          </div>
        )}

        {!loading && filtered.length > 0 && (
          <>
            <div className="overflow-x-auto rounded-lg border border-gray-700">
              <table className="w-full text-left text-sm">
                <thead className="bg-gray-800 text-xs uppercase tracking-wide text-gray-400">
                  <tr>
                    <th className="px-4 py-3">Repo</th>
                    <th className="px-4 py-3">Scope</th>
                    <th className="px-4 py-3">Tracker</th>
                    <th className="px-4 py-3">Started</th>
                    <th className="px-4 py-3">Duration</th>
                    <th className="px-4 py-3">Status</th>
                    <th className="px-4 py-3 text-right">Iter</th>
                    <th className="px-4 py-3 text-right">Tasks</th>
                    <th className="px-4 py-3 text-right">Pass Rate</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-gray-700 bg-gray-800">
                  {filtered.map((session) => (
                    <tr
                      key={session.session_id}
                      className="transition-colors hover:bg-gray-700/50"
                    >
                      <td className="px-4 py-3">
                        <Link
                          href={`/sessions/${encodeURIComponent(session.session_id)}`}
                          className="font-medium text-blue-400 hover:text-blue-300 hover:underline"
                        >
                          {session.repo}
                        </Link>
                      </td>
                      <td className="px-4 py-3 text-gray-300">
                        {session.scope || session.epic || '—'}
                      </td>
                      <td className="px-4 py-3">
                        {session.tracker ? (
                          <span className="rounded bg-gray-700 px-2 py-0.5 text-xs uppercase text-gray-200">
                            {session.tracker}
                          </span>
                        ) : (
                          '—'
                        )}
                      </td>
                      <td className="px-4 py-3 whitespace-nowrap text-xs text-gray-300">
                        {formatDate(session.started_at)}
                      </td>
                      <td className="px-4 py-3 whitespace-nowrap text-xs text-gray-400">
                        {formatDuration(session.started_at, session.ended_at)}
                      </td>
                      <td className="px-4 py-3">
                        {session.ended_at ? (
                          <span className="text-xs text-gray-300">
                            {session.end_reason || 'ended'}
                          </span>
                        ) : (
                          <span className="inline-flex items-center gap-1.5 text-xs text-green-400">
                            <span className="inline-block h-2 w-2 rounded-full bg-green-400" />
                            Running
                          </span>
                        )}
                      </td>
                      <td className="px-4 py-3 text-right tabular-nums text-gray-300">
                        {session.iterations}
                      </td>
                      <td className="px-4 py-3 text-right tabular-nums text-gray-300">
                        {session.tasks_closed}
                      </td>
                      <td
                        className={`px-4 py-3 text-right tabular-nums font-medium ${passRateColor(session.pass_rate)}`}
                      >
                        {(session.pass_rate * 100).toFixed(0)}%
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {hasMore && (
              <div className="mt-6 text-center">
                <button
                  onClick={handleLoadMore}
                  disabled={loadingMore}
                  className="rounded-lg border border-gray-600 bg-gray-800 px-6 py-2 text-sm font-medium text-gray-200 transition-colors hover:bg-gray-700 disabled:opacity-50"
                >
                  {loadingMore ? 'Loading...' : 'Load more'}
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
