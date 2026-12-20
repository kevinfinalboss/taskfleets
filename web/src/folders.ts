import type { RunbookSummary } from './types';

export interface FolderNode {
  name: string;
  path: string;
  /** Runbooks in this folder and every folder under it. */
  count: number;
  children: FolderNode[];
}

/** Builds the folder tree of some runbooks; runbooks without a folder sit at the root. */
export function folderTree(runbooks: RunbookSummary[]): FolderNode[] {
  const root: FolderNode = { name: '', path: '', count: 0, children: [] };
  for (const rb of runbooks) {
    let node = root;
    for (const part of splitFolder(rb.folder)) {
      const path = node.path ? `${node.path}/${part}` : part;
      let child = node.children.find((c) => c.name === part);
      if (!child) {
        child = { name: part, path, count: 0, children: [] };
        node.children.push(child);
      }
      child.count++;
      node = child;
    }
  }
  const sort = (nodes: FolderNode[]) => {
    nodes.sort((a, b) => a.name.localeCompare(b.name));
    nodes.forEach((n) => sort(n.children));
  };
  sort(root.children);
  return root.children;
}

export function splitFolder(folder?: string): string[] {
  return (folder ?? '')
    .split('/')
    .map((p) => p.trim())
    .filter(Boolean);
}

/** Whether a runbook's folder is the given folder or one under it. */
export function inFolder(folder: string | undefined, selected: string): boolean {
  if (!selected) return true;
  const f = splitFolder(folder).join('/');
  return f === selected || f.startsWith(`${selected}/`);
}
