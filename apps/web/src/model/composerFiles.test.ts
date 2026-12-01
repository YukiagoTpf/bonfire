import { describe, expect, it, vi } from "vitest";

import { clipboardFiles, draftFileName, droppedFiles, insertPaths, pathForSession, routeComposerFiles } from "./composerFiles";

const ID = "m1/native/claude:a";
const WSL = "m1/wsl:Ubuntu/codex:a/sub";
const folder = new File([], "folder");
const png = new File(["image"], "shot.png", { type: "image/png" });
const text = new File(["text"], "notes.txt", { type: "text/plain" });
const base = { sessionId: ID, machine: "dev-box", caps: { images: true, files: true }, canUpload: true };
const item = (file: File, directory: boolean) => ({ file, directory });
const local = { localMachineId: "m1", pathForFile: (file: File) => "/home/me/project/" + file.name };

describe("composer file inputs", () => {
  it("pastes clipboard files only when there is no HTML rendition", () => {
    const files = [png] as unknown as FileList;
    expect(clipboardFiles({ files, types: ["Files", "text/plain"] })).toEqual([png]);
    expect(clipboardFiles({ files, types: ["text/html", "Files", "text/plain"] })).toEqual([]);
    expect(draftFileName(new File([], "", { type: "image/png" }), true, new Date(2025, 0, 1, 1, 2, 3))).toBe("粘贴的图片-010203.png");
    expect(draftFileName(png, true)).toBe("shot.png");
  });

  it("detects dropped directories and works with a FileList on browsers without item entries", () => {
    const items = [
      { kind: "string" },
      { kind: "file", webkitGetAsEntry: () => ({ isDirectory: true }), getAsFile: () => folder },
      { kind: "file", webkitGetAsEntry: () => null, getAsFile: () => text },
    ] as unknown as DataTransferItemList;
    const files = [text] as unknown as FileList;
    expect(droppedFiles({ items, files })).toEqual([item(folder, true), item(text, false)]);
    expect(droppedFiles({ items: [] as unknown as DataTransferItemList, files })).toEqual([item(text, false)]);
  });

  it("uploads regular dropped files and inserts local folders with a separator", () => {
    const result = routeComposerFiles([item(folder, true), item(png, false), item(text, false)], { ...base, ...local });
    expect(result.paths).toEqual(["/home/me/project/folder/"]);
    expect(result.files).toEqual([{ file: png, name: png.name }, { file: text, name: text.name }]);
    expect(result.notice).toBeUndefined();
  });

  it("explains paths on another machine or in the browser without adding a directory", () => {
    const pathForFile = vi.fn(local.pathForFile);
    expect(routeComposerFiles([item(folder, true)], { ...base, pathForFile, localMachineId: "m2" })).toMatchObject({
      paths: [], files: [], notice: "文件夹在这台电脑上，dev-box 上用不了这个路径",
    });
    expect(pathForFile).not.toHaveBeenCalled();
    expect(routeComposerFiles([item(folder, true)], base)).toMatchObject({
      paths: [], files: [], notice: "浏览器拿不到文件夹路径，可以直接把路径打进来",
    });
  });

  it("inserts paths for local Alt-drops and for files rejected by caps", () => {
    expect(routeComposerFiles([item(png, false)], { ...base, ...local, preferPath: true })).toMatchObject({
      paths: ["/home/me/project/shot.png"], files: [],
    });
    const imagesOnly = { ...base, caps: { images: true, files: false } };
    expect(routeComposerFiles([item(text, false)], { ...imagesOnly, ...local }).paths).toEqual(["/home/me/project/notes.txt"]);
    expect(routeComposerFiles([item(text, false)], imagesOnly).notice).toBe("这个会话不收这类文件");
    expect(routeComposerFiles([item(png, false)], { ...base, preferPath: true }).files).toHaveLength(1);
    expect(routeComposerFiles([item(png, false)], { ...base, canUpload: false }).files).toEqual([]);
  });
});

describe("session paths", () => {
  it("quotes the complete directory path and inserts several paths at the caret", () => {
    const paths = ["/home/me/my project/", "C:\\test\\note.txt"];
    const result = insertPaths("read then", paths, 4);
    expect(result.value).toBe('read "/home/me/my project/" C:\\test\\note.txt then');
    expect(result.value.slice(result.caret)).toBe(" then");
    expect(insertPaths("read ", ["/tmp/"], 5).value).toBe("read /tmp/");
  });

  it("adds the platform separator once for directories, keeping files unchanged", () => {
    expect(pathForSession("/home/me/project", ID, "m1", true)).toBe("/home/me/project/");
    expect(pathForSession("/home/me/project/", ID, "m1", true)).toBe("/home/me/project/");
    expect(pathForSession("C:\\me\\project", ID, "m1", true)).toBe("C:\\me\\project\\");
    expect(pathForSession("C:\\me\\project\\", ID, "m1", true)).toBe("C:\\me\\project\\");
    expect(pathForSession("C:\\me\\project\\a.txt", ID, "m1")).toBe("C:\\me\\project\\a.txt");
    expect(pathForSession("/tmp/file.txt", ID, "m1")).toBe("/tmp/file.txt");
    expect(pathForSession("/tmp/file.txt", ID, "m10")).toBeNull();
    expect(pathForSession("relative/folder", ID, "m1")).toBeNull();
  });

  it("converts Windows drive and same-distro UNC paths for WSL, rejecting other shares", () => {
    expect(pathForSession("C:\\dir\\x", WSL, "m1")).toBe("/mnt/c/dir/x");
    expect(pathForSession("D:\\dir\\x", WSL, "m1", true)).toBe("/mnt/d/dir/x/");
    expect(pathForSession("\\\\wsl.localhost\\Ubuntu\\home\\me", WSL, "m1", true)).toBe("/home/me/");
    expect(pathForSession("\\\\wsl$\\ubuntu\\home\\me\\x", WSL, "m1")).toBe("/home/me/x");
    expect(pathForSession("\\\\wsl$\\Ubuntu", WSL, "m1", true)).toBe("/");
    expect(pathForSession("\\\\wsl$\\Debian\\home\\me", WSL, "m1", true)).toBeNull();
    expect(pathForSession("\\\\server\\share\\folder", WSL, "m1")).toBeNull();
  });
});
