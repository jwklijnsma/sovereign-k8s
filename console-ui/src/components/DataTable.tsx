import { useMemo, useState, type ReactNode } from "react";
import { Table, Tbody, Td, Th, Thead, Tr, ActionsColumn, type IAction, type ThProps } from "@patternfly/react-table";

export type Col<T> = { title: string; cell: (o: T) => ReactNode; sort?: (o: T) => string | number; width?: 10 | 15 | 20 | 25 | 30 | 40 | 50 | 60 };

// A sortable PatternFly table. Columns that have `sort` get sort buttons.
export function DataTable<T>({ label, cols, rows, rowKey, actions, compact = true }: {
  label: string; cols: Col<T>[]; rows: T[]; rowKey: (o: T) => string; actions?: (o: T) => IAction[]; compact?: boolean;
}) {
  const [by, setBy] = useState<{ index: number; dir: "asc" | "desc" } | null>(null);
  const sorted = useMemo(() => {
    if (!by || !cols[by.index]?.sort) return rows;
    const f = cols[by.index].sort!;
    const out = [...rows].sort((a, b) => {
      const x = f(a), y = f(b);
      return typeof x === "number" && typeof y === "number" ? x - y : String(x).localeCompare(String(y), undefined, { numeric: true });
    });
    return by.dir === "desc" ? out.reverse() : out;
  }, [rows, by, cols]);

  const sortProps = (i: number): ThProps["sort"] | undefined => cols[i].sort ? {
    sortBy: by ? { index: by.index, direction: by.dir } : {},
    onSort: (_e, index, dir) => setBy({ index, dir }),
    columnIndex: i,
  } : undefined;

  return (
    <Table aria-label={label} variant={compact ? "compact" : undefined} isStriped={false}>
      <Thead>
        <Tr>
          {cols.map((c, i) => <Th key={c.title || i} sort={sortProps(i)} width={c.width} modifier={c.width ? undefined : "fitContent"}>{c.title}</Th>)}
          {actions && <Th screenReaderText="Actions" />}
        </Tr>
      </Thead>
      <Tbody>
        {sorted.map((o) => (
          <Tr key={rowKey(o)}>
            {cols.map((c, i) => <Td key={c.title || i} dataLabel={c.title}>{c.cell(o)}</Td>)}
            {actions && <Td isActionCell><ActionsColumn items={actions(o)} /></Td>}
          </Tr>
        ))}
      </Tbody>
    </Table>
  );
}
