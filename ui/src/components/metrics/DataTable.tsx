interface Props {
  head: string[];
  rows: string[][];
}

// The same data as in the chart above it, as text.
function DataTable({ head, rows }: Props) {
  return (
    <details className="metrics-table">
      <summary>Show as table</summary>
      <div>
        <table>
          <thead>
            <tr>{head.map((name) => <th key={name}>{name}</th>)}</tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row[0]}>{row.map((cell, i) => <td key={head[i]}>{cell}</td>)}</tr>
            ))}
          </tbody>
        </table>
      </div>
    </details>
  );
}

export default DataTable;
