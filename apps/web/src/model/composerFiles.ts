import { refParts } from "@/net/fleet";

import { runsOnMachine } from "./localMachine";
import type { AgentCaps } from "./types";

export function hasFileDrag(event: { dataTransfer: Pick<DataTransfer, "types"> | null }): boolean {
  return event.dataTransfer?.types.includes("Files") ?? false;
}

export function clipboardFiles(data: Pick<DataTransfer, "files" | "types">): File[] {
  return data.types.includes("text/html") ? [] : Array.from(data.files);
}

export function draftFileName(file: File, pasted: boolean, now = new Date()): string {
  if (file.name) return file.name;
  if (pasted && file.type.startsWith("image/")) {
    const time = [now.getHours(), now.getMinutes(), now.getSeconds()].map((part) => String(part).padStart(2, "0")).join("");
    return `粘贴的图片-${time}.png`;
  }
  return "未命名文件";
}

type DroppedFile = { file: File | null; directory: boolean };

export function droppedFiles(data: Pick<DataTransfer, "items" | "files">): DroppedFile[] {
  const items = Array.from(data.items).filter((item) => item.kind === "file");
  if (!items.length) return Array.from(data.files, (file) => ({ file, directory: false }));
  return items.map((item) => ({
    directory: item.webkitGetAsEntry?.()?.isDirectory ?? false,
    file: item.getAsFile(),
  }));
}

const DRIVE_PATH = /^([a-z]):[\\/](.*)$/iu;
const UNC_PATH = /^\\\\[^\\]+\\[^\\]+/u;
const WSL_PATH = /^\\\\(?:wsl\.localhost|wsl\$)\\([^\\]+)(?:\\(.*))?$/iu;

export function pathForSession(localPath: string, sessionId: string, localMachineId?: string, directory = false): string | null {
  if (!localMachineId || !runsOnMachine(sessionId, localMachineId)) return null;
  const { envId } = refParts(sessionId);
  const drive = DRIVE_PATH.exec(localPath);
  let path: string;
  let separator = "/";

  if (envId.startsWith("wsl:")) {
    const wsl = WSL_PATH.exec(localPath);
    if (drive?.[1]) path = `/mnt/${drive[1].toLowerCase()}/${(drive[2] ?? "").replaceAll("\\", "/")}`;
    else if (wsl?.[1]?.toLowerCase() === envId.slice(4).toLowerCase()) path = `/${(wsl[2] ?? "").replaceAll("\\", "/")}`;
    else return null;
  } else if (drive || UNC_PATH.test(localPath)) {
    path = localPath.replaceAll("/", "\\");
    separator = "\\";
  } else if (localPath.startsWith("/")) {
    path = localPath;
  } else {
    return null;
  }

  return directory && !path.endsWith(separator) ? path + separator : path;
}

export function insertPaths(value: string, paths: readonly string[], start: number, end = start): { value: string; caret: number } {
  const before = value.slice(0, start);
  const after = value.slice(end);
  const quoted = paths.map((path) => /[\s"]/u.test(path) ? `"${path.replaceAll('"', '\\"')}"` : path).join(" ");
  const insert = before && !/\s$/u.test(before) ? " " + quoted : quoted;
  const gap = after && !/^\s/u.test(after) ? " " : "";
  return { value: before + insert + gap + after, caret: before.length + insert.length };
}

export function routeComposerFiles(
  items: readonly DroppedFile[],
  {
    sessionId, machine, localMachineId, pathForFile, caps, canUpload, preferPath = false, pasted = false,
  }: {
    sessionId: string;
    machine: string;
    localMachineId?: string;
    pathForFile?: (file: File) => string;
    caps: Pick<AgentCaps, "images" | "files">;
    canUpload: boolean;
    preferPath?: boolean;
    pasted?: boolean;
  },
): { paths: string[]; files: { file: File; name: string }[]; notice?: string } {
  const paths: string[] = [];
  const files: { file: File; name: string }[] = [];
  let notice: string | undefined;
  const local = Boolean(pathForFile && localMachineId && runsOnMachine(sessionId, localMachineId));
  const pathFor = (file: File, directory: boolean) => pathForSession(pathForFile?.(file) ?? "", sessionId, localMachineId, directory);

  for (const { file, directory } of items) {
    if (directory) {
      if (!pathForFile) notice ??= "浏览器拿不到文件夹路径，可以直接把路径打进来";
      else if (!local) notice ??= `文件夹在这台电脑上，${machine} 上用不了这个路径`;
      else {
        const path = file && pathFor(file, true);
        if (path) paths.push(path);
        else notice ??= "拿不到这个文件夹的路径，可以直接把路径打进来";
      }
      continue;
    }
    if (!file) continue;
    const accepted = file.type.startsWith("image/") ? caps.images : caps.files;
    if (local && (preferPath || !accepted)) {
      const path = pathFor(file, false);
      if (path) {
        paths.push(path);
        continue;
      }
      if (preferPath) {
        notice ??= `拿不到 ${file.name} 的路径`;
        continue;
      }
    }
    if (!accepted) notice ??= "这个会话不收这类文件";
    else if (!canUpload) notice ??= "这个空间不能上传文件";
    else files.push({ file, name: draftFileName(file, pasted) });
  }
  return { paths, files, notice };
}
