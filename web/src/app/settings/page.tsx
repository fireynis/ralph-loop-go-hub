'use client';

import { useEffect, useState } from 'react';

interface RedactedWebhook {
  index: number;
  url: string;
  format: string;
  has_secret: boolean;
  events: string[];
  passed_only: boolean;
}

interface HubSettings {
  storage_driver: string;
  retention_days: number;
  stale_timeout: string;
  api_auth_enabled: boolean;
  dashboard_auth_enabled: boolean;
  webhooks: RedactedWebhook[];
}

export default function SettingsPage() {
  const [settings, setSettings] = useState<HubSettings | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [testResults, setTestResults] = useState<Record<number, string>>({});

  useEffect(() => {
    fetch('/api/v1/settings')
      .then((res) => {
        if (!res.ok) throw new Error(`API error: ${res.status}`);
        return res.json();
      })
      .then((data: HubSettings) => setSettings(data))
      .catch((err) => setError(err instanceof Error ? err.message : 'Failed to load settings'))
      .finally(() => setLoading(false));
  }, []);

  async function testWebhook(index: number) {
    setTestResults((prev) => ({ ...prev, [index]: 'Sending...' }));
    try {
      const res = await fetch('/api/v1/webhooks/test', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ index }),
      });
      if (!res.ok) {
        setTestResults((prev) => ({ ...prev, [index]: `HTTP ${res.status}` }));
        return;
      }
      const data = await res.json();
      const first = data.results?.[0];
      setTestResults((prev) => ({
        ...prev,
        [index]: first?.ok ? 'OK (delivered)' : `Failed: ${first?.error || 'unknown'}`,
      }));
    } catch (err) {
      setTestResults((prev) => ({
        ...prev,
        [index]: err instanceof Error ? err.message : 'Failed',
      }));
    }
  }

  const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8080';

  return (
    <div className="mx-auto max-w-4xl">
      <h1 className="text-3xl font-bold tracking-tight text-white">Settings</h1>

      {loading && <p className="mt-6 text-sm text-gray-400">Loading...</p>}
      {error && (
        <div className="mt-6 rounded-lg border border-red-800 bg-red-900/30 px-4 py-3 text-sm text-red-300">
          {error}
        </div>
      )}

      {settings && (
        <>
          <section className="mt-8 grid grid-cols-2 gap-4 sm:grid-cols-4">
            <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
              <p className="text-xs uppercase text-gray-500">Storage</p>
              <p className="mt-1 font-medium text-gray-100">{settings.storage_driver}</p>
            </div>
            <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
              <p className="text-xs uppercase text-gray-500">Stale Timeout</p>
              <p className="mt-1 font-medium text-gray-100">{settings.stale_timeout}</p>
            </div>
            <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
              <p className="text-xs uppercase text-gray-500">Retention</p>
              <p className="mt-1 font-medium text-gray-100">
                {settings.retention_days > 0 ? `${settings.retention_days} days` : 'Unlimited'}
              </p>
            </div>
            <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
              <p className="text-xs uppercase text-gray-500">Auth</p>
              <p className="mt-1 text-sm font-medium text-gray-100">
                API: {settings.api_auth_enabled ? 'on' : 'open'} · Dash: {settings.dashboard_auth_enabled ? 'on' : 'open'}
              </p>
            </div>
          </section>

          <section className="mt-10">
            <h2 className="text-xl font-semibold text-gray-200">Connect Ralph Loop</h2>
            <p className="mt-1 text-sm text-gray-400">
              Point a local or CI Ralph Loop instance at this hub.
            </p>
            <pre className="mt-3 overflow-x-auto rounded-lg border border-gray-700 bg-gray-950 p-4 text-xs text-gray-200">
{`ralph-loop-tui \\
  -tracker linear -linear-team ENG \\
  -hub-url ${origin} \\
  -hub-api-key <your-api-key>`}
            </pre>
          </section>

          <section className="mt-10">
            <h2 className="text-xl font-semibold text-gray-200">Webhooks</h2>
            <p className="mt-1 text-sm text-gray-400">
              Configured outbound webhook endpoints (raw, Slack, Discord, ntfy).
            </p>

            <div className="mt-6">
              {settings.webhooks.length === 0 ? (
                <div className="rounded-lg border border-gray-700 bg-gray-800 px-6 py-8 text-center">
                  <p className="text-sm text-gray-400">No webhooks configured.</p>
                </div>
              ) : (
                <div className="space-y-4">
                  {settings.webhooks.map((hook) => (
                    <div key={hook.index} className="rounded-lg border border-gray-700 bg-gray-800 p-5">
                      <div className="flex flex-wrap items-start justify-between gap-4">
                        <div className="space-y-2">
                          <div className="flex items-center gap-2">
                            <span className="font-mono text-sm text-gray-200">{hook.url}</span>
                            <span className="rounded bg-gray-700 px-2 py-0.5 text-xs uppercase text-gray-300">
                              {hook.format}
                            </span>
                            {hook.has_secret && (
                              <span className="rounded bg-emerald-500/20 px-2 py-0.5 text-xs text-emerald-300">
                                HMAC signed
                              </span>
                            )}
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            {hook.events.length > 0 ? (
                              hook.events.map((ev) => (
                                <span key={ev} className="rounded-full bg-gray-700 px-2.5 py-0.5 text-xs text-gray-200">
                                  {ev}
                                </span>
                              ))
                            ) : (
                              <span className="text-xs text-gray-400">All events</span>
                            )}
                            {hook.passed_only && (
                              <span className="rounded-full bg-amber-500/20 px-2.5 py-0.5 text-xs text-amber-300">
                                passed_only
                              </span>
                            )}
                          </div>
                        </div>
                        <div className="flex items-center gap-3">
                          {testResults[hook.index] && (
                            <span className="text-xs text-gray-300">{testResults[hook.index]}</span>
                          )}
                          <button
                            onClick={() => testWebhook(hook.index)}
                            className="rounded border border-indigo-600 bg-indigo-900/30 px-3 py-1.5 text-xs font-medium text-indigo-200 hover:bg-indigo-900/50"
                          >
                            Test
                          </button>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </section>
        </>
      )}
    </div>
  );
}
