import { Worker } from "@hooks/useWorkersData";

interface Host {
  name: string;
  workers: Worker[];
  // As measured last by one of the workers, because they all see the same disk.
  disk?: { free: number; total: number; measured: string };
}

// Workers are called [token name]@[host name], or only one of both.
function splitName(worker: Worker): [name: string, host: string] {
  const at = worker.hostname.lastIndexOf("@");
  if (at < 0) return [worker.hostname, worker.hostname];
  return [worker.hostname.slice(0, at), worker.hostname.slice(at + 1)];
}

function groupByHost(workers: Worker[]): Host[] {
  const hosts = new Map<string, Host>();
  for (const worker of workers) {
    const name = splitName(worker)[1];
    const host: Host = hosts.get(name) ?? { name, workers: [] };
    hosts.set(name, host);
    host.workers.push(worker);
    const diag = worker.diagnostics;
    if (diag?.disk_total_bytes && !(host.disk && host.disk.measured >= diag.collected_at)) {
      host.disk = { free: diag.disk_free_bytes, total: diag.disk_total_bytes, measured: diag.collected_at };
    }
  }
  return [...hosts.values()];
}

const DISK_WARNING = 75, DISK_CRITICAL = 90;

const usedPercent = ({ free, total }: { free: number; total: number }) =>
  Math.round(100 * (total - free) / total);

function formatBytes(bytes: number): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${value.toFixed(unit === 0 || value >= 100 ? 0 : 1)} ${units[unit]}`;
}

export type { Host };
export { DISK_CRITICAL, DISK_WARNING, formatBytes, groupByHost, splitName, usedPercent };
