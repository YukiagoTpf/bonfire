// Adapted from t3code's oxlint-plugin-t3code/rules/require-suppression-reason.ts
// (https://github.com/pingdotgg/t3code, MIT License, Copyright (c) 2026 T3
// Tools Inc.); see THIRD_PARTY_NOTICES.md. Changed: Effect diagnostics
// dropped, messages reworded.
import { defineRule, type ESTree } from "@oxlint/plugins";

const DIRECTIVE = /^\s*\*?\s*(?:(?:oxlint|eslint)-(?:disable|enable)|@ts-(?:expect-error|ignore|nocheck))/u;
const TS_DIRECTIVE = /^\s*\*?\s*@ts-(?:expect-error|ignore|nocheck)(?![\w-])(.*)$/su;
const EMPTY_COMMENT = /^[\s*]*$/u;

const MESSAGE =
  "Say why: end the directive with `-- reason`, or put the reason in a comment on the line above.";

export default defineRule({
  meta: {
    type: "suggestion",
    docs: { description: "Require every lint or type-check suppression to say why." },
  },
  create(context) {
    const { sourceCode } = context;
    return {
      Program() {
        const comments = sourceCode.getAllComments();
        const ownLineByEndLine = new Map<number, ESTree.Comment>();
        for (const comment of comments) {
          const { line, column } = comment.loc.start;
          if ((sourceCode.lines[line - 1] ?? "").slice(0, column).trim() === "") {
            ownLineByEndLine.set(comment.loc.end.line, comment);
          }
        }

        const explainedAbove = (directive: ESTree.Comment) => {
          let above = ownLineByEndLine.get(directive.loc.start.line - 1);
          while (above && (DIRECTIVE.test(above.value) || EMPTY_COMMENT.test(above.value))) {
            above = ownLineByEndLine.get(above.loc.start.line - 1);
          }
          return above !== undefined;
        };

        for (const directive of sourceCode.getDisableDirectives().directives) {
          if (directive.type === "enable" || directive.justification?.trim()) continue;
          if (explainedAbove(directive.node)) continue;
          context.report({ loc: directive.node.loc, message: MESSAGE });
        }

        for (const comment of comments) {
          const after = TS_DIRECTIVE.exec(comment.value)?.[1];
          if (after === undefined || after.replace(/^[\s:-]+/u, "").trim()) continue;
          if (explainedAbove(comment)) continue;
          context.report({ loc: comment.loc, message: MESSAGE });
        }
      },
    };
  },
});
