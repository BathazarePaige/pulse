// Pulse's load test: our customers' programs, calling the API. Quiet tenants
// arrive at a fixed rate that climbs in steps, and one noisy tenant can join
// them. Pass and fail are our objective, for every step.
import http from 'k6/http';
import { SharedArray } from 'k6/data';

// What to run: the steps' rates, how long each one lasts, and the noisy tenant's rate.
const RATES = (__ENV.RATES || '100').split(',').map(Number);
const HOLD = Number(__ENV.HOLD || 30);
const NOISY = Number(__ENV.NOISY || 0);
const API = __ENV.PULSE_URL || 'http://host.docker.internal:8080/v1';

// Made by load/seed.sh: one API key and two monitors per customer.
const tenants = new SharedArray('tenants', () => JSON.parse(open('/data/tenants.json')));

export const options = {
  scenarios: {},
  thresholds: {},
  summaryTrendStats: ['med', 'p(99)', 'max'],
  discardResponseBodies: true,
};

// Ten seconds of warm-up first: k6 starts its users, and every service its
// connections. It doesn't count.
const WARM = 10;
options.scenarios.warm = {
  executor: 'constant-arrival-rate', exec: 'quiet',
  rate: RATES[0], timeUnit: '1s', duration: `${WARM}s`, preAllocatedVUs: 50, maxVUs: 600,
};

// An open model: requests arrive on time whether or not the last ones are done.
RATES.forEach((rate, i) => {
  const name = `at${rate}`;
  options.scenarios[name] = {
    executor: 'constant-arrival-rate', exec: 'quiet',
    rate, timeUnit: '1s', duration: `${HOLD}s`, startTime: `${WARM + i * HOLD}s`,
    preAllocatedVUs: 50, maxVUs: 600,
  };
  // The objective: 99% of requests under 300 ms, and no server errors.
  options.thresholds[`http_req_duration{scenario:${name}}`] = ['p(99)<300'];
  options.thresholds[`http_req_failed{scenario:${name}}`] = ['rate<0.01'];
});

if (NOISY > 0) {
  options.scenarios.noisy = {
    executor: 'constant-arrival-rate', exec: 'noisy',
    rate: NOISY, timeUnit: '1s', duration: `${HOLD * RATES.length}s`, startTime: `${WARM}s`,
    preAllocatedVUs: 20, maxVUs: 200,
  };
  // Not part of the objective: these only make k6 count what the noisy tenant got back.
  options.thresholds['http_reqs{scenario:noisy}'] = ['count>=0'];
  options.thresholds['http_reqs{scenario:noisy,status:429}'] = ['count>=0'];
}

// Every request names its route, so a thousand monitors are one line, not a thousand.
const get = (t, path, name) => http.get(`${API}${path}`, {
  headers: { Authorization: `Bearer ${t.key}` }, tags: { name }, timeout: '10s',
});

// A quiet tenant: mostly reading, now and then renaming a monitor.
export function quiet() {
  const t = tenants[1 + Math.floor(Math.random() * (tenants.length - 1))];
  const m = t.monitors[Math.floor(Math.random() * t.monitors.length)];
  const roll = Math.random();
  if (roll < 0.6) {
    get(t, '/monitors', 'GET /monitors');
  } else if (roll < 0.85) {
    get(t, `/monitors/${m}/checks`, 'GET /monitors/{id}/checks');
  } else if (roll < 0.95) {
    get(t, `/monitors/${m}`, 'GET /monitors/{id}');
  } else {
    http.patch(`${API}/monitors/${m}`, JSON.stringify({ name: `site ${roll.toFixed(3)}` }), {
      headers: { Authorization: `Bearer ${t.key}`, 'Content-Type': 'application/json' },
      tags: { name: 'PATCH /monitors/{id}' }, timeout: '10s',
    });
  }
}

// The noisy tenant: one program, asking for the same list as fast as we let it.
export function noisy() {
  get(tenants[0], '/monitors', 'GET /monitors');
}

const ms = (v) => (v === undefined ? '-' : `${v.toFixed(v < 10 ? 1 : 0)} ms`);
const pct = (v) => `${((v || 0) * 100).toFixed(1)}%`;
const row = (...cells) => cells.map((c, i) => String(c).padEnd([8, 7, 9, 9, 16][i] || 0)).join(' ');

// The few lines we read, in place of k6's own page of numbers.
export function handleSummary(data) {
  const m = (name) => (data.metrics[name] || { values: {} }).values;
  const kept = (name) => Object.values(data.metrics[name].thresholds).every((t) => t.ok);
  const lines = [row('step', 'ok/s', 'p50', 'p99', 'failed', 'objective')];
  for (const rate of RATES) {
    const [took, failed] = ['http_req_duration', 'http_req_failed'].map((k) => `${k}{scenario:at${rate}}`);
    const { med, 'p(99)': p99 } = m(took);
    const { rate: share, passes, fails } = m(failed);
    lines.push(row(`${rate}/s`, (fails / HOLD).toFixed(0), ms(med), ms(p99), `${pct(share)} (${passes})`,
      kept(took) && kept(failed) ? 'pass' : 'FAIL'));
  }
  if (NOISY > 0) {
    const all = m('http_reqs{scenario:noisy}').count || 0;
    const refused = m('http_reqs{scenario:noisy,status:429}').count || 0;
    lines.push(row('noisy', ((all - refused) / (HOLD * RATES.length)).toFixed(0), '', '',
      `${pct(refused / all)} 429`));
  }
  const dropped = m('dropped_iterations').count || 0;
  lines.push(`k6: ${dropped} requests never sent, ${m('vus_max').max} virtual users at most`);
  return { stdout: `${lines.join('\n')}\n` };
}
