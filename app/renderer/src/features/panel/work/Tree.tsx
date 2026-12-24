// The file rows of the sidebar: a collapsible folder tree with file icons and
// change letters (Files), or the flat list a filter narrows to. A folder row
// shows only its chevron and name; a file row its glyph and name.

import { useEffect, useMemo, useRef } from "react";
import { baseOf, shortenPath, type ChangeKind, type FileNode } from "../../../lib/changes";
import { t } from "../../../lib/i18n";
import { FileIcon } from "../FileIcon";
import { IconChevronRightSmall } from "./icons";
import { FileCounts } from "./WorkParts";

export interface TreeCount {
  additions: number;
  removals: number;
}

function RowShell({
  path,
  depth,
  selected,
  highlighted,
  dir,
  expanded,
  marks,
  title,
  onClick,
  children,
}: {
  path: string;
  depth: number;
  selected: boolean;
  highlighted: boolean;
  dir?: boolean;
  expanded?: boolean;
  marks?: ChangeKind;
  title?: string;
  onClick(): void;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      role="treeitem"
      className="rw-row"
      data-path={path}
      data-dir={dir || undefined}
      data-selected={selected || undefined}
      data-highlighted={highlighted || undefined}
      aria-level={depth + 1}
      aria-expanded={dir ? expanded : undefined}
      title={title}
      style={{ paddingInlineStart: `${8 + depth * 14}px` }}
      onClick={onClick}
    >
      {children}
      {marks && (
        <span className="rw-letter" data-kind={marks} title={marks === "add" ? "Added" : marks === "del" ? "Deleted" : "Modified"}>
          {marks === "add" ? "A" : marks === "del" ? "D" : "M"}
        </span>
      )}
    </button>
  );
}

function FolderRows({
  nodes,
  depth,
  expanded,
  onToggle,
  selected,
  onSelect,
  kinds,
}: {
  nodes: FileNode[];
  depth: number;
  expanded: ReadonlySet<string>;
  onToggle(path: string): void;
  selected: string;
  onSelect(path: string): void;
  kinds?: Record<string, ChangeKind>;
}) {
  return (
    <>
      {nodes.map((node) => {
        if (node.dir) {
          const open = expanded.has(node.path);
          return (
            <div key={node.path} role="none">
              <RowShell
                path={node.path}
                depth={depth}
                selected={false}
                highlighted={false}
                dir
                expanded={open}
                marks={kinds?.[node.path]}
                title={node.path}
                onClick={() => onToggle(node.path)}
              >
                <IconChevronRightSmall className="rw-chev" />
                <span className="rw-name">{node.name}</span>
              </RowShell>
              {open && !!node.children?.length && (
                <FolderRows nodes={node.children} depth={depth + 1} expanded={expanded} onToggle={onToggle} selected={selected} onSelect={onSelect} kinds={kinds} />
              )}
            </div>
          );
        }
        return (
          <RowShell
            key={node.path}
            path={node.path}
            depth={depth}
            selected={selected === node.path}
            highlighted={false}
            title={node.path}
            onClick={() => onSelect(node.path)}
          >
            <FileIcon name={baseOf(node.path)} />
            <span className="rw-name">{node.name}</span>
          </RowShell>
        );
      })}
    </>
  );
}

export function FileTree({
  variant,
  tree,
  flat,
  query,
  expanded,
  onToggle,
  selected,
  onSelect,
  kinds,
  counts,
}: {
  variant: "review" | "files";
  tree: FileNode[];
  flat: string[] | null;
  query: string;
  expanded: ReadonlySet<string>;
  onToggle(path: string): void;
  selected: string;
  onSelect(path: string): void;
  kinds?: Record<string, ChangeKind>;
  counts?: Record<string, TreeCount>;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const filtering = query.trim() !== "";

  const rowsKey = useMemo(() => `${selected}|${query}|${expanded.size}`, [selected, query, expanded]);

  useEffect(() => {
    const box = ref.current;
    if (!box) return;
    const row = box.querySelector<HTMLElement>('[data-selected="true"], [data-highlighted="true"]');
    if (!row) return;
    const top = row.offsetTop;
    const bottom = top + row.offsetHeight;
    if (top < box.scrollTop + 4) box.scrollTop = Math.max(0, top - 6);
    else if (bottom > box.scrollTop + box.clientHeight - 6) box.scrollTop = bottom - box.clientHeight + 8;
  }, [rowsKey]);

  if (filtering && flat) {
    return (
      <div className="rw-tree" ref={ref} role="tree" aria-label={variant === "review" ? "Changed files" : "Workspace files"}>
        {flat.length === 0 ? (
          <div className="rw-side-message">{variant === "review" ? t("rv.noChangedMatch") : t("rv.noMatch")}</div>
        ) : (
          flat.map((path, i) => (
            <button
              key={path}
              type="button"
              className="rw-row rw-row-flat"
              role="treeitem"
              aria-level={1}
              data-path={path}
              data-highlighted={i === 0 || selected === path || undefined}
              data-selected={selected === path || undefined}
              title={path}
              onClick={() => onSelect(path)}
            >
              <FileIcon name={baseOf(path)} />
              <span className="rw-name rw-name-flat">{shortenPath(path, variant === "review" ? 21 : 26)}</span>
              {variant === "review" && counts?.[path] && <FileCounts additions={counts[path]!.additions} removals={counts[path]!.removals} />}
              {variant === "files" && kinds?.[path] && (
                <span className="rw-letter" data-kind={kinds[path]}>
                  {kinds[path] === "add" ? "A" : kinds[path] === "del" ? "D" : "M"}
                </span>
              )}
            </button>
          ))
        )}
      </div>
    );
  }

  return (
    <div className="rw-tree" ref={ref} role="tree" aria-label={variant === "review" ? "Changed files" : "Workspace files"}>
      <FolderRows nodes={tree} depth={0} expanded={expanded} onToggle={onToggle} selected={selected} onSelect={onSelect} kinds={variant === "files" ? kinds : undefined} />
    </div>
  );
}
