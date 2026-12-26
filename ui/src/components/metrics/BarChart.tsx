import { useState } from "react";
import { useWidth } from "@hooks/useWidth";
import DataTable from "./DataTable";
import { count, percent } from "./format";

const ROW = 26;
const BAR = 16;
const RIGHT = 52;

interface Bar {
  name: string;
  value: number;
}

interface Props {
  title: string;
  unit: string;
  bars: Bar[]; // largest first
  total: number; // may be more than the sum of the bars
}

function BarChart({ title, unit, bars, total }: Props) {
  const { ref, width } = useWidth<HTMLDivElement>();
  const [at, setAt] = useState<number | null>(null);

  const left = Math.min(width * 0.45, Math.max(...bars.map(({ name }) => name.length)) * 7 + 12);
  const length = (value: number) => Math.max(4, value / bars[0].value * (width - left - RIGHT));
  const share = (value: number) => percent(100 * value / total);
  const height = bars.length * ROW;

  return (
    <>
      <div className="metrics-chart" ref={ref}>
        {width > 0 && (
          <svg
            viewBox={`0 0 ${width} ${height}`}
            height={height}
            role="img"
            aria-label={`${title}, same values as in the table below`}
            onPointerLeave={() => setAt(null)}
          >
            {bars.map(({ name, value }, i) => {
              const y = i * ROW + (ROW - BAR) / 2, w = length(value);
              return (
                <g key={name} onPointerMove={() => setAt(i)}>
                  <rect y={i * ROW} width={width} height={ROW} fill="transparent" />
                  <text x={left - 8} y={y + 12} textAnchor="end">{name}</text>
                  <path
                    d={`M${left},${y}h${w - 4}q4,0 4,4v${BAR - 8}q0,4 -4,4h${4 - w}z`}
                    fill="var(--metrics-1)"
                  />
                  <text x={left + w + 6} y={y + 12}>{count(value)}</text>
                </g>
              );
            })}
          </svg>
        )}
        {at !== null && bars[at] && (
          <div className="metrics-tip" style={{ top: at * ROW + ROW, left }}>
            <strong>{count(bars[at].value)}</strong> {unit}, {share(bars[at].value)}
          </div>
        )}
      </div>
      <DataTable
        head={["Name", unit, "Share"]}
        rows={bars.map(({ name, value }) => [name, count(value), share(value)])}
      />
    </>
  );
}

export type { Bar };
export default BarChart;
