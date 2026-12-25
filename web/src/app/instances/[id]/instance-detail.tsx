'use client';

import { useCallback, useEffect, useMemo, useState } from 'react';
import { usePathname } from 'next/navigation';
import Link from 'next/link';
import { PhaseIndicator } from '@/components/phase-indicator';
import { IterationTable } from '@/components/iteration-table';
import type { IterationRecord } from '@/components/iteration-table';
import { useInstanceStore } from '@/store/instances';
import type { Session } from '@/lib/types';
import {
  LineChart,
  Line,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
  ResponsiveContainer,
} from 'recharts';

function extractInstanceId(pathname: string): string {
  const clean = pathname.replace(/\/+$/, '');
  const idx = clean.indexOf('/instances/');
  if (idx < 0) return '';
  return decodeURIComponent(clean.slice(idx + '/instances/'.length));
}

function formatDuration(ms: number): string {
  const totalSeconds = Math.floor(ms / 1000);
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${minutes}m ${seconds}s`;
}

function getStatusBadge(status: string) {
  const styles: Record<string, string> = {
    running: 'bg-emerald-900/50 text-emerald-300 border-emerald-700',
    stale: 'bg-amber-900/50 text-amber-300 border-amber-700',
    ended: 'bg-gray-700/50 text-gray-300 border-gray-600',
    unknown: 'bg-yellow-900/50 text-yellow-300 border-yellow-700',
  };
  const style = styles[status] ?? styles.unknown;
  return (
    <span className={`inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs font-medium ${style}`}>
      {status}
    </span>
  );
}

function computePassRateData(records: IterationRecord[]) {
  const sorted = [...records].sort(
    (a, b) => new Date(a.timestamp).getTime() - new Date(b.timestamp).getTime(),
  );
  let passed = 0;
  return sorted.map((r, idx) => {
    if (r.passed) passed += 1;
    return {
      label: `#${idx + 1}`,
      passRate: Math.round((passed / (idx + 1)) * 100),
    };
  });
}

function computeDurationData(records: IterationRecord[]) {
  const sorted = [...records].sort(
    (a, b) => new Date(a.timestamp).getTime() - new Date(b.timestamp).getTime(),
  );
  return sorted.map((r, idx) => ({
    label: `#${idx + 1}`,
    durationSeconds: Math.round(r.duration_ms / 1000),
  }));
}

export default function InstanceDetailPage() {
  const pathname = usePathname();
  const instanceId = useMemo(() => extractInstanceId(pathname), [pathname]);

  const instance = useInstanceStore((state) => state.instances.get(instanceId));
  const recentEvents = useInstanceStore((state) => state.recentEvents);

  const [records, setRecords] = useState<IterationRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [sessionsLoading, setSessionsLoading] = useState(true);
  const [confirmCloseId, setConfirmCloseId] = useState<string | null>(null);
  const [closingSession, setClosingSession] = useState<string | null>(null);
  const [controlMsg, setControlMsg] = useState<string | null>(null);
  const [steerText, setSteerText] = useState('');

  const fetchData = useCallback(async () => {
    if (!instanceId) return;
    try {
      const [histRes, sessRes] = await Promise.all([
        fetch(`/api/v1/instances/${encodeURIComponent(instanceId)}/history?limit=100`),
        fetch(`/api/v1/sessions?instance_id=${encodeURIComponent(instanceId)}&limit=50`),
      ]);
      if (histRes.ok) {
        setRecords((await histRes.json()) ?? []);
        setError(null);
      } else {
        setError(`Failed to fetch history: ${histRes.status}`);
      }
      if (sessRes.ok) {
        setSessions((await sessRes.json()) ?? []);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load history');
    } finally {
      setLoading(false);
      setSessionsLoading(false);
    }
  }, [instanceId]);

  useEffect(() => {
    fetchData();
  }, [fetchData]);

  // Refresh history & sessions when a new live WS event arrives for this instance.
  const latestEventId = recentEvents.find((e) => e.instance_id === instanceId)?.event_id;
  useEffect(() => {
    if (latestEventId) {
      fetchData();
    }
  }, [latestEventId, fetchData]);

  async function sendCommand(command: string, payload?: Record<string, unknown>) {
    setControlMsg(null);
    try {
      const res = await fetch(`/api/v1/instances/${encodeURIComponent(instanceId)}/commands`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ command, payload: payload ?? {} }),
      });
      if (!res.ok) {
        const d = await res.json().catch(() => ({}));
        setControlMsg(`Error: ${d.error || res.status}`);
        return;
      }
      setControlMsg(`Queued "${command}" command`);
      if (command === 'steer') setSteerText('');
    } catch (err) {
      setControlMsg(err instanceof Error ? err.message : 'Failed to send command');
    }
  }

  async function closeSession(sessionId: string) {
    setClosingSession(sessionId);
    setControlMsg(null);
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
      setConfirmCloseId(null);
      await fetchData();
    } catch (err) {
      setControlMsg(err instanceof Error ? err.message : 'Failed to close session');
    } finally {
      setClosingSession(null);
    }
  }

  const analytics = instance?.context?.analytics;
  const passRateData = useMemo(() => computePassRateData(records), [records]);
  const durationData = useMemo(() => computeDurationData(records), [records]);
  const scopeLabel = instance?.scope || instance?.epic;

  const passRate =
    analytics && analytics.passed_count + analytics.failed_count > 0
      ? Math.round((analytics.passed_count / (analytics.passed_count + analytics.failed_count)) * 100)
      : null;

  return (
    <div className="mx-auto max-w-6xl">
      <Link
        href="/"
        className="mb-6 inline-flex items-center gap-1 text-sm text-gray-400 hover:text-gray-200 transition-colors"
      >
        ← Back to overview
      </Link>

      <div className="mb-6 flex flex-wrap items-start justify-between gap-4">
        <div>
          <div className="flex flex-wrap items-center gap-3 mb-1">
            <h1 className="text-3xl font-bold tracking-tight text-white">
              {instance?.repo ?? instanceId}
            </h1>
            {instance && getStatusBadge(instance.status)}
            {instance?.tracker && (
              <span className="rounded bg-indigo-500/20 px-2 py-0.5 text-xs font-medium uppercase text-indigo-300">
                {instance.tracker}
              </span>
            )}
          </div>
          {scopeLabel && <p className="text-gray-400 text-lg">{scopeLabel}</p>}
        </div>

        {/* Remote control actions */}
        <div className="flex flex-wrap items-center gap-2">
          <button
            onClick={() => sendCommand('pause')}
            className="rounded border border-amber-700 bg-amber-900/30 px-3 py-1.5 text-xs font-medium text-amber-200 hover:bg-amber-900/50"
          >
            Pause
          </button>
          <button
            onClick={() => sendCommand('resume')}
            className="rounded border border-emerald-700 bg-emerald-900/30 px-3 py-1.5 text-xs font-medium text-emerald-200 hover:bg-emerald-900/50"
          >
            Resume
          </button>
          <button
            onClick={() => sendCommand('skip')}
            className="rounded border border-sky-700 bg-sky-900/30 px-3 py-1.5 text-xs font-medium text-sky-200 hover:bg-sky-900/50"
          >
            Skip Task
          </button>
          <button
            onClick={() => sendCommand('stop')}
            className="rounded border border-red-700 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-200 hover:bg-red-900/50"
          >
            Stop
          </button>
        </div>
      </div>

      {/* Steer form */}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (steerText.trim()) sendCommand('steer', { note: steerText.trim() });
        }}
        className="mb-6 flex gap-2"
      >
        <input
          type="text"
          value={steerText}
          onChange={(e) => setSteerText(e.target.value)}
          placeholder="Send steering note for next phase..."
          className="flex-1 rounded border border-gray-700 bg-gray-800 px-3 py-1.5 text-sm text-gray-100 placeholder-gray-500 focus:border-indigo-500 focus:outline-none"
        />
        <button
          type="submit"
          className="rounded bg-indigo-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-indigo-500"
        >
          Send Note
        </button>
      </form>

      {controlMsg && (
        <div className="mb-6 rounded border border-gray-700 bg-gray-800 px-4 py-2 text-xs text-gray-200">
          {controlMsg}
        </div>
      )}

      {/* Phase Indicator */}
      <section className="mb-8">
        <h2 className="text-sm font-medium uppercase tracking-wide text-gray-500 mb-3">
          Pipeline Phase
        </h2>
        <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
          <PhaseIndicator currentPhase={instance?.context?.current_phase ?? ''} />
        </div>
      </section>

      {/* Stats row */}
      <section className="mb-8 grid grid-cols-2 gap-4 sm:grid-cols-5">
        <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Iterations</p>
          <p className="mt-1 text-2xl font-bold text-white">
            {instance?.context?.current_iteration ?? records.length}
          </p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Pass Rate</p>
          <p
            className={`mt-1 text-2xl font-bold ${
              passRate !== null && passRate >= 70
                ? 'text-emerald-400'
                : passRate !== null
                  ? 'text-amber-400'
                  : 'text-gray-400'
            }`}
          >
            {passRate !== null ? `${passRate}%` : '--'}
          </p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Tasks Closed</p>
          <p className="mt-1 text-2xl font-bold text-white">{analytics?.tasks_closed ?? 0}</p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Avg Duration</p>
          <p className="mt-1 text-2xl font-bold text-white">
            {analytics?.avg_duration_ms ? formatDuration(analytics.avg_duration_ms) : '--'}
          </p>
        </div>
        <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
          <p className="text-xs font-medium uppercase tracking-wide text-gray-500">Cost</p>
          <p className="mt-1 text-2xl font-bold text-white">
            {analytics?.total_cost_usd ? `$${analytics.total_cost_usd.toFixed(2)}` : '--'}
          </p>
        </div>
      </section>

      {/* Sessions */}
      <section className="mb-8">
        <h2 className="mb-3 text-sm font-medium uppercase tracking-wide text-gray-500">
          Sessions
        </h2>
        {sessionsLoading ? (
          <p className="text-sm text-gray-400">Loading sessions...</p>
        ) : sessions.length === 0 ? (
          <div className="rounded-lg border border-gray-700 bg-gray-800 px-4 py-6 text-center">
            <p className="text-sm text-gray-400">No sessions found for this instance.</p>
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-gray-700">
            <table className="w-full text-left text-sm">
              <thead className="bg-gray-800 text-xs uppercase tracking-wide text-gray-400">
                <tr>
                  <th className="px-4 py-3">Session</th>
                  <th className="px-4 py-3">Started</th>
                  <th className="px-4 py-3">Status</th>
                  <th className="px-4 py-3">Iterations</th>
                  <th className="px-4 py-3">Tasks</th>
                  <th className="px-4 py-3"></th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-700 bg-gray-800">
                {sessions.map((sess) => (
                  <tr key={sess.session_id} className="transition-colors hover:bg-gray-700/50">
                    <td className="px-4 py-2.5">
                      <Link
                        href={`/sessions/${encodeURIComponent(sess.session_id)}`}
                        className="font-mono text-xs text-blue-400 hover:text-blue-300 hover:underline"
                      >
                        {sess.session_id.slice(0, 8)}...
                      </Link>
                    </td>
                    <td className="px-4 py-2.5 whitespace-nowrap text-xs text-gray-400">
                      {new Date(sess.started_at).toLocaleString()}
                    </td>
                    <td className="px-4 py-2.5">
                      {sess.ended_at ? (
                        <span className="inline-flex items-center rounded-full border border-gray-600 bg-gray-700/50 px-2.5 py-0.5 text-xs font-medium text-gray-300">
                          ended
                        </span>
                      ) : (
                        <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-700 bg-emerald-900/50 px-2.5 py-0.5 text-xs font-medium text-emerald-300">
                          <span className="inline-block h-1.5 w-1.5 rounded-full bg-emerald-400" />
                          running
                        </span>
                      )}
                    </td>
                    <td className="px-4 py-2.5 tabular-nums text-gray-300">{sess.iterations}</td>
                    <td className="px-4 py-2.5 tabular-nums text-gray-300">{sess.tasks_closed}</td>
                    <td className="px-4 py-2.5 text-right">
                      {!sess.ended_at && (
                        confirmCloseId === sess.session_id ? (
                          <div className="inline-flex items-center gap-2">
                            <button
                              onClick={() => closeSession(sess.session_id)}
                              disabled={closingSession === sess.session_id}
                              className="rounded bg-red-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-red-500 disabled:opacity-50"
                            >
                              {closingSession === sess.session_id ? 'Closing...' : 'Confirm'}
                            </button>
                            <button
                              onClick={() => setConfirmCloseId(null)}
                              className="rounded border border-gray-600 px-2.5 py-1 text-xs text-gray-300 hover:bg-gray-700"
                            >
                              Cancel
                            </button>
                          </div>
                        ) : (
                          <button
                            onClick={() => setConfirmCloseId(sess.session_id)}
                            className="rounded border border-red-700 bg-red-900/30 px-3 py-1 text-xs font-medium text-red-300 hover:bg-red-900/50"
                          >
                            Close
                          </button>
                        )
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Charts */}
      {error && (
        <div className="mb-8 rounded-lg border border-red-800 bg-red-900/30 px-4 py-3">
          <p className="text-sm text-red-300">{error}</p>
        </div>
      )}

      {!loading && !error && records.length > 0 && (
        <section className="mb-8 grid gap-6 lg:grid-cols-2">
          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <h3 className="mb-4 text-sm font-medium uppercase tracking-wide text-gray-400">
              Pass Rate Over Time
            </h3>
            <ResponsiveContainer width="100%" height={250}>
              <LineChart data={passRateData}>
                <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                <XAxis dataKey="label" stroke="#6B7280" tick={{ fill: '#9CA3AF', fontSize: 12 }} />
                <YAxis stroke="#6B7280" tick={{ fill: '#9CA3AF', fontSize: 12 }} domain={[0, 100]} />
                <Tooltip
                  contentStyle={{
                    backgroundColor: '#1F2937',
                    border: '1px solid #374151',
                    borderRadius: '0.5rem',
                    color: '#F3F4F6',
                  }}
                />
                <Line type="monotone" dataKey="passRate" stroke="#10B981" strokeWidth={2} dot={{ r: 3 }} />
              </LineChart>
            </ResponsiveContainer>
          </div>

          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <h3 className="mb-4 text-sm font-medium uppercase tracking-wide text-gray-400">
              Duration Trend (s)
            </h3>
            <ResponsiveContainer width="100%" height={250}>
              <LineChart data={durationData}>
                <CartesianGrid strokeDasharray="3 3" stroke="#374151" />
                <XAxis dataKey="label" stroke="#6B7280" tick={{ fill: '#9CA3AF', fontSize: 12 }} />
                <YAxis stroke="#6B7280" tick={{ fill: '#9CA3AF', fontSize: 12 }} />
                <Tooltip
                  contentStyle={{
                    backgroundColor: '#1F2937',
                    border: '1px solid #374151',
                    borderRadius: '0.5rem',
                    color: '#F3F4F6',
                  }}
                />
                <Line type="monotone" dataKey="durationSeconds" stroke="#3B82F6" strokeWidth={2} dot={{ r: 3 }} />
              </LineChart>
            </ResponsiveContainer>
          </div>
        </section>
      )}

      {/* Iteration Table */}
      <section>
        <h2 className="mb-4 text-sm font-medium uppercase tracking-wide text-gray-500">
          Iteration History
        </h2>
        {loading ? (
          <p className="text-sm text-gray-400">Loading...</p>
        ) : error ? null : (
          <IterationTable records={records} />
        )}
      </section>
    </div>
  );
}
