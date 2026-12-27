import { KeyboardEvent, PointerEvent, useState } from "react";
import type { History } from "@hooks/useMetrics";
import { useWidth } from "@hooks/useWidth";
import DataTable from "./DataTable";
import { count, Format, seconds } from "./format";

const HEIGHT = 200;
const LEFT = 56;
const RIGHT = 12;
const TOP = 8;
const BOTTOM = 24;
const DAY = 86400;

interface Props {
  title: string;
  names: string[]; // at most 3
  history: History;
  format: Format;
}

const MINUTE = 60;

// The next value that is easy to divide by 4, in the unit it is shown in.
function axisMax(max: number, format: Format): number {
  if (format === count) max = Math.max(4, max);
  if (max <= 0) return 1;
  if (format === seconds && max > MINUTE) return MINUTE * axisMax(max / MINUTE, count);
  const power = 10 ** Math.floor(Math.log10(max));
  // The axis has 4 steps. Those of counts must be whole numbers.
  const fits = (v: number) => v >= max && (format !== count || v % 4 === 0);
  return [1, 2, 4, 6, 8, 10, 12].map((m) => m * power).find(fits) ?? max;
}

const formatTime = (time: number, options: Intl.DateTimeFormatOptions) =>
  new Date(time * 1000).toLocaleString("en-GB", options);

function LineChart({ title, names, history: { times, series }, format }: Props) {
  const { ref, width } = useWidth<HTMLDivElement>();
  const [at, setAt] = useState<number | null>(null);

  const start = times[0], end = times[times.length - 1];
  const max = axisMax(Math.max(0, ...series.flatMap((points) => [...points.values()])), format);
  const x = (time: number) => LEFT + (time - start) / (end - start) * (width - LEFT - RIGHT);
  const y = (value: number) => TOP + (1 - value / max) * (HEIGHT - TOP - BOTTOM);

  const long = end - start > DAY;
  const day: Intl.DateTimeFormatOptions = { day: "numeric", month: "short" };
  const clock: Intl.DateTimeFormatOptions = { hour: "2-digit", minute: "2-digit" };
  const value = (points: History["series"][number], time: number) => {
    const v = points.get(time);
    return v === undefined ? "–" : format(v);
  };

  const line = (points: History["series"][number]) => {
    let path = "", open = false;
    for (const time of times) {
      const v = points.get(time);
      // h0 draws a dot, so that a value without neighbours is visible.
      if (v !== undefined) path += open ? `L${x(time).toFixed(1)},${y(v).toFixed(1)}` : `M${x(time).toFixed(1)},${y(v).toFixed(1)}h0`;
      open = v !== undefined;
    }
    return path;
  };

  const onPointerMove = (event: PointerEvent) => {
    const left = event.currentTarget.getBoundingClientRect().left;
    const part = (event.clientX - left - LEFT) / (width - LEFT - RIGHT);
    setAt(Math.max(0, Math.min(times.length - 1, Math.round(part * (times.length - 1)))));
  };
  const onKeyDown = (event: KeyboardEvent) => {
    const move = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
    if (!move) return;
    event.preventDefault();
    setAt((i) => Math.max(0, Math.min(times.length - 1, (i ?? times.length - 1) + move)));
  };

  const shown = at === null ? undefined : times[at];
  return (
    <>
      <div className="metrics-chart" ref={ref}>
        {width > 0 && (
          <svg
            viewBox={`0 0 ${width} ${HEIGHT}`}
            height={HEIGHT}
            tabIndex={0}
            role="img"
            aria-label={`${title}, same values as in the table below`}
            onPointerMove={onPointerMove}
            onPointerLeave={() => setAt(null)}
            onFocus={() => setAt(times.length - 1)}
            onBlur={() => setAt(null)}
            onKeyDown={onKeyDown}
          >
            {[0, 1, 2, 3, 4].map((i) => max * i / 4).map((v) => (
              <g key={v}>
                <line x1={LEFT} x2={width - RIGHT} y1={y(v)} y2={y(v)} stroke="var(--metrics-grid)" />
                <text x={LEFT - 8} y={y(v) + 4} textAnchor="end">{format(v)}</text>
              </g>
            ))}
            {(["start", "middle", "middle", "end"] as const).map((anchor, i) => {
              const time = start + (end - start) * i / 3;
              return (
                <text key={time} x={x(time)} y={HEIGHT - 6} textAnchor={anchor}>
                  {formatTime(time, long ? day : clock)}
                </text>
              );
            })}
            {shown !== undefined && (
              <line x1={x(shown)} x2={x(shown)} y1={TOP} y2={HEIGHT - BOTTOM} stroke="var(--metrics-text-2)" />
            )}
            {series.map((points, i) => {
              const last = shown ?? times.findLast((time) => points.has(time));
              const v = last === undefined ? undefined : points.get(last);
              return (
                <g key={names[i]}>
                  <path
                    d={line(points)}
                    fill="none"
                    stroke={`var(--metrics-${i + 1})`}
                    strokeWidth={2}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                  />
                  {last !== undefined && v !== undefined && (
                    <circle
                      cx={x(last)}
                      cy={y(v)}
                      r={4}
                      fill={`var(--metrics-${i + 1})`}
                      stroke="var(--metrics-surface)"
                      strokeWidth={2}
                    />
                  )}
                </g>
              );
            })}
          </svg>
        )}
        {shown !== undefined && (
          <div
            className="metrics-tip"
            style={x(shown) < width / 2 ? { left: x(shown) + 12 } : { right: width - x(shown) + 12 }}
          >
            <div className="metrics-muted">{formatTime(shown, { ...day, ...clock })}</div>
            {series.map((points, i) => (
              <div key={names[i]}>
                <span className="metrics-key" style={{ background: `var(--metrics-${i + 1})` }} />
                <strong>{value(points, shown)}</strong> {names[i]}
              </div>
            ))}
          </div>
        )}
      </div>
      <DataTable
        head={["Time", ...names]}
        rows={times.map((time) => [
          formatTime(time, { year: "numeric", ...day, ...clock }),
          ...series.map((points) => value(points, time)),
        ]).reverse()}
      />
    </>
  );
}

export default LineChart;
