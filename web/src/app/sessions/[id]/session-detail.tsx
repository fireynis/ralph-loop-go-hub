'use client';

import { useCallback, useEffect, useMemo, useState } from 'react';
import { usePathname } from 'next/navigation';
import Link from 'next/link';
import { useInstanceStore } from '@/store/instances';
import type { Session, RalphEvent } from '@/lib/types';

function extractSessionId(pathname: string): string {
  const clean = pathname.replace(/\/+$/, '');
  const idx = clean.indexOf('/sessions/');
  if (idx < 0) return '';
  return decodeURIComponent(clean.slice(idx + '/sessions/'.length));
}

function formatDate(ts: string): string {
  return new Date(ts).toLocaleString();
}

function passRateColor(rate: number): string {
  if (rate >= 0.8) return 'text-green-400';
  if (rate >= 0.5) return 'text-yellow-400';
  return 'text-red-400';
}

type BadgeStyle = { bg: string; text: string };

function eventBadgeStyle(eventType: string, data?: { passed?: boolean }): BadgeStyle {
  if (eventType === 'session.started' || eventType === 'session.ended') {
    return { bg: 'bg-blue-900/50 border-blue-700', text: 'text-blue-300' };
  }
  if (eventType === 'iteration.completed') {
    if (data?.passed) {
      return { bg: 'bg-green-900/50 border-green-700', text: 'text-green-300' };
    }
    return { bg: 'bg-red-900/50 border-red-700', text: 'text-red-300' };
  }
  if (eventType === 'phase.changed') {
    return { bg: 'bg-purple-900/50 border-purple-700', text: 'text-purple-300' };
  }
  if (eventType === 'task.claimed' || eventType === 'task.closed') {
    return { bg: 'bg-amber-900/50 border-amber-700', text: 'text-amber-300' };
  }
  return { bg: 'bg-gray-700/50 border-gray-600', text: 'text-gray-300' };
}

function eventSummary(event: RalphEvent): string | null {
  const d = event.data;
  if (!d) return null;

  switch (event.type) {
    case 'session.started':
      return d.max_iterations != null ? `Max iterations: ${d.max_iterations}` : null;
    case 'session.ended':
      return d.reason || null;
    case 'iteration.started':
      return [
        d.iteration != null ? `Iteration #${d.iteration}` : null,
        d.phase ? `phase ${d.phase}` : null,
        d.task_id || null,
      ].filter(Boolean).join(' · ');
    case 'iteration.completed':
      return [
        d.iteration != null ? `Iteration #${d.iteration}` : null,
        d.task_id || null,
        d.passed != null ? (d.passed ? 'Passed' : 'Failed') : null,
        d.duration_ms != null ? `${(d.duration_ms / 1000).toFixed(1)}s` : null,
        d.review_cycles != null ? `${d.review_cycles} cycle(s)` : null,
        d.notes || null,
      ].filter(Boolean).join(' · ');
    case 'phase.changed':
      return d.from && d.to ? `${d.from} → ${d.to}` : d.phase || null;
    case 'task.claimed':
      return [d.task_id, d.task_title || d.description].filter(Boolean).join(' — ');
    case 'task.closed':
      return [
        d.task_id,
        d.task_title,
        d.final_verdict,
        d.commit_hash ? `commit ${d.commit_hash.slice(0, 8)}` : null,
      ].filter(Boolean).join(' · ');
    default:
      return d.notes || d.description || d.reason || null;
  }
}

interface SessionDetailResponse {
  session: Session;
  events: RalphEvent[];
}

export default function SessionDetailPage() {
  const pathname = usePathname();
  const sessionId = useMemo(() => extractSessionId(pathname), [pathname]);
  const recentEvents = useInstanceStore((s) => s.recentEvents);

  const [session, setSession] = useState<Session | null>(null);
  const [events, setEvents] = useState<RalphEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [closing, setClosing] = useState(false);
  const [confirmClose, setConfirmClose] = useState(false);
  const [typeFilter, setTypeFilter] = useState('all');
  const [expandedJson, setExpandedJson] = useState<string | null>(null);

  const fetchSession = useCallback(async () => {
    if (!sessionId) return;
    try {
      const res = await fetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}`);
      if (!res.ok) throw new Error(`API error: ${res.status}`);
      const data: SessionDetailResponse = await res.json();
      setSession(data.session);
      setEvents(data.events);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to fetch session');
    } finally {
      setLoading(false);
    }
  }, [sessionId]);

  useEffect(() => {
    fetchSession();
  }, [fetchSession]);

  const latestLiveEventId = recentEvents.find((e) => e.context?.session_id === sessionId)?.event_id;
  useEffect(() => {
    if (latestLiveEventId) {
      fetchSession();
    }
  }, [latestLiveEventId, fetchSession]);

  async function closeSession() {
    setClosing(true);
    setError(null);
    try {
      const res = await fetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}/end`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ reason: 'manual_close' }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.error || `API error: ${res.status}`);
      }
      const data: SessionDetailResponse = await res.json();
      setSession(data.session);
      setEvents(data.events);
      setConfirmClose(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to close session');
    } finally {
      setClosing(false);
    }
  }

  const eventTypes = useMemo(() => Array.from(new Set(events.map((e) => e.type))).sort(), [events]);
  const visibleEvents = useMemo(
    () => [...events].reverse().filter((e) => typeFilter === 'all' || e.type === typeFilter),
    [events, typeFilter],
  );

  if (loading) {
    return <p className="text-sm text-gray-400">Loading...</p>;
  }

  if (!session) {
    return (
      <div className="rounded-lg border border-red-800 bg-red-900/30 px-4 py-3">
        <p className="text-sm text-red-300">{error || 'Session not found'}</p>
      </div>
    );
  }

  const scopeLabel = session.scope || session.epic;

  return (
    <div className="mx-auto max-w-5xl">
      <div className="mb-4 flex items-center gap-4 text-sm">
        <Link href="/sessions" className="text-gray-400 hover:text-gray-200">
          ← Sessions
        </Link>
        <Link
          href={`/instances/${encodeURIComponent(session.instance_id)}`}
          className="text-blue-400 hover:text-blue-300"
        >
          Instance: {session.instance_id}
        </Link>
      </div>

      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-3xl font-bold tracking-tight text-white">{session.repo}</h1>
          <div className="mt-2 flex flex-wrap items-center gap-3 text-sm text-gray-400">
            {scopeLabel && (
              <span className="rounded-full bg-gray-800 px-3 py-0.5 text-gray-300">{scopeLabel}</span>
            )}
            {session.tracker && (
              <span className="rounded bg-indigo-500/20 px-2 py-0.5 text-xs uppercase text-indigo-300">
                {session.tracker}
              </span>
            )}
            <span className="font-mono text-xs text-gray-500">{session.session_id}</span>
          </div>
        </div>
        {!session.ended_at && (
          confirmClose ? (
            <div className="flex items-center gap-2">
              <button
                onClick={closeSession}
                disabled={closing}
                className="rounded-lg bg-red-600 px-4 py-2 text-sm font-medium text-white hover:bg-red-500 disabled:opacity-50"
              >
                {closing ? 'Closing...' : 'Confirm Close'}
              </button>
              <button
                onClick={() => setConfirmClose(false)}
                className="rounded-lg border border-gray-600 px-4 py-2 text-sm text-gray-300 hover:bg-gray-800"
              >
                Cancel
              </button>
            </div>
          ) : (
            <button
              onClick={() => setConfirmClose(true)}
              className="rounded-lg border border-red-700 bg-red-900/30 px-4 py-2 text-sm font-medium text-red-300 hover:bg-red-900/50"
            >
              Close Session
            </button>
          )
        )}
      </div>

      {error && (
        <div className="mt-4 rounded-lg border border-red-800 bg-red-900/30 px-4 py-3 text-sm text-red-300">
          {error}
        </div>
      )}

      <div className="mt-8 grid grid-cols-2 gap-4 sm:grid-cols-5">
        <div className="rounded-lg border border-gray-700 bg-gray-800 px-4 py-3">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Started</p>
          <p className="mt-1 text-sm text-gray-200">{formatDate(session.started_at)}</p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 px-4 py-3">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Ended</p>
          <p className="mt-1 text-sm">
            {session.ended_at ? (
              <span className="text-gray-200">{formatDate(session.ended_at)}</span>
            ) : (
              <span className="inline-flex items-center gap-1.5 text-green-400">
                <span className="inline-block h-2 w-2 rounded-full bg-green-400" />
                Running
              </span>
            )}
          </p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 px-4 py-3">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Iterations</p>
          <p className="mt-1 text-lg font-semibold tabular-nums text-gray-200">{session.iterations}</p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 px-4 py-3">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Tasks Closed</p>
          <p className="mt-1 text-lg font-semibold tabular-nums text-gray-200">{session.tasks_closed}</p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 px-4 py-3">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Pass Rate</p>
          <p className={`mt-1 text-lg font-semibold tabular-nums ${passRateColor(session.pass_rate)}`}>
            {(session.pass_rate * 100).toFixed(0)}%
          </p>
        </div>
      </div>

      <section className="mt-10">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h2 className="text-xl font-semibold text-gray-200">Events</h2>
            <p className="mt-1 text-sm text-gray-400">
              {visibleEvents.length} of {events.length} event{events.length !== 1 ? 's' : ''}
            </p>
          </div>
          <select
            value={typeFilter}
            onChange={(e) => setTypeFilter(e.target.value)}
            className="rounded border border-gray-700 bg-gray-800 px-3 py-1.5 text-sm text-gray-200"
          >
            <option value="all">All event types</option>
            {eventTypes.map((t) => (
              <option key={t} value={t}>{t}</option>
            ))}
          </select>
        </div>

        <div className="mt-6 overflow-x-auto rounded-lg border border-gray-700">
          <table className="w-full text-left text-sm">
            <thead className="bg-gray-800 text-xs uppercase tracking-wide text-gray-400">
              <tr>
                <th className="px-4 py-3">Time</th>
                <th className="px-4 py-3">Type</th>
                <th className="px-4 py-3">Details</th>
                <th className="px-4 py-3 text-right">Raw</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-700 bg-gray-800">
              {visibleEvents.map((event) => {
                const badge = eventBadgeStyle(event.type, event.data);
                const summary = eventSummary(event);
                const isOpen = expandedJson === event.event_id;
                return (
                  <tr key={event.event_id} className="align-top transition-colors hover:bg-gray-700/40">
                    <td className="px-4 py-2.5 whitespace-nowrap text-xs text-gray-400">
                      {formatDate(event.timestamp)}
                    </td>
                    <td className="px-4 py-2.5">
                      <span className={`inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs font-medium ${badge.bg} ${badge.text}`}>
                        {event.type}
                      </span>
                    </td>
                    <td className="px-4 py-2.5 text-sm text-gray-300">
                      <div>
                        {event.data?.task_url && event.data?.task_id ? (
                          <a
                            href={event.data.task_url}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="mr-2 font-mono text-indigo-400 hover:underline"
                          >
                            {event.data.task_id}
                          </a>
                        ) : null}
                        {summary || '—'}
                      </div>
                      {isOpen && (
                        <pre className="mt-2 max-w-2xl overflow-x-auto rounded bg-gray-900 p-3 text-xs text-gray-300">
                          {JSON.stringify(event, null, 2)}
                        </pre>
                      )}
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      <button
                        onClick={() => setExpandedJson(isOpen ? null : event.event_id)}
                        className="text-xs text-gray-400 hover:text-gray-200"
                      >
                        {isOpen ? 'Hide' : 'JSON'}
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
