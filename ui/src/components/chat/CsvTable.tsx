import { useMemo } from "react";
import { sortedRowOrder, type CsvSort } from "../../lib/csv";

// A semantic table of literal cell text, sorted only in the display (FS-03.R120).
export function CsvTable({ rows, columns, sort, onSort, hasHeader, onHeaderChange }: {
  rows: string[][];
  columns: number;
  sort: CsvSort | null;
  onSort: (sort: CsvSort) => void;
  hasHeader: boolean;
  onHeaderChange: (hasHeader: boolean) => void;
}) {
  const header = hasHeader ? rows[0] : undefined;
  const data = useMemo(() => hasHeader ? rows.slice(1) : rows, [rows, hasHeader]);
  const order = useMemo(() => sortedRowOrder(data, sort), [data, sort]);
  const choose = (column: number) => onSort({
    column,
    direction: sort?.column === column && sort.direction === "ascending" ? "descending" : "ascending",
  });
  return (
    <>
    <label className="file-viewer-csv-header">
      <input type="checkbox" checked={hasHeader} onChange={(event) => onHeaderChange(event.target.checked)} />
      First row contains column names
    </label>
    <div className="file-viewer-csv" tabIndex={0} role="region" aria-label="CSV table">
      <table className="file-viewer-csv-table">
        <thead>
          <tr>
            {Array.from({ length: columns }, (_, column) => (
              <th key={column} scope="col" aria-sort={sort?.column === column ? sort.direction : undefined}>
                <button type="button" onClick={() => choose(column)}>
                  {header?.[column] || column + 1}
                  {sort?.column === column && <span aria-hidden="true">{sort.direction === "ascending" ? " ▲" : " ▼"}</span>}
                </button>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {order.map((index) => (
            <tr key={index}>
              {data[index].map((cell, column) => <td key={column}>{cell}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
    </>
  );
}
