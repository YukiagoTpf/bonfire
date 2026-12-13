import { describe, expect, it } from "vitest";

import { baseSnapshot } from "@/dev/fixtures/base";
import { failureText, MaybeDoneError } from "@/model/transport";

import {
  canRemoveProject,
  mapRemoveProjectHubError,
  REMOVE_PROJECT_CONFIRM_BODY,
  REMOVE_PROJECT_MAYBE,
  removeProjectConfirmTitle,
} from "./removeProject";

describe("removeProject model helpers", () => {
  it("enables project removal only for owner with ledger and remove_project capabilities", () => {
    const owner = baseSnapshot();
    expect(canRemoveProject(owner.hub)).toBe(true);

    const noCap = baseSnapshot();
    noCap.hub.caps.removeProject = false;
    expect(canRemoveProject(noCap.hub)).toBe(false);

    const noLedger = baseSnapshot();
    noLedger.hub.caps.ledger = false;
    expect(canRemoveProject(noLedger.hub)).toBe(false);

    const limited = baseSnapshot();
    limited.hub.role = "limited";
    expect(canRemoveProject(limited.hub)).toBe(false);

    const readonly = baseSnapshot();
    readonly.hub.role = "readonly";
    expect(canRemoveProject(readonly.hub)).toBe(false);
  });

  it("formats confirmation copy and hub error messages with MaybeDoneError support", () => {
    expect(removeProjectConfirmTitle("acme-api")).toBe("移除项目「acme-api」？");
    expect(REMOVE_PROJECT_CONFIRM_BODY).toBe(
      "只从列表里拿掉，文件夹不动。会话会归到上一级项目或「其他会话」；任务和账本保留，再添加这个文件夹就会回来。",
    );

    expect(failureText("没移除成", new Error(mapRemoveProjectHubError("not_found")))).toBe(
      "没移除成：找不到这个项目，可能已经移除了",
    );
    expect(failureText("没移除成", new Error(mapRemoveProjectHubError("permission_denied")))).toBe(
      "没移除成：只有主人能移除",
    );

    const maybe = new MaybeDoneError(REMOVE_PROJECT_MAYBE);
    const renderedMaybe = failureText("没移除成", maybe);
    expect(renderedMaybe).toBe("可能已经移除了，看看项目列表");
    expect(renderedMaybe).not.toContain("没移除成");
    expect(renderedMaybe).not.toContain("再点一次");
  });
});
