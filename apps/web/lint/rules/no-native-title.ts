// Adapted from t3code's oxlint-plugin-t3code/rules/no-native-title-tooltip.ts
// (https://github.com/pingdotgg/t3code, MIT License, Copyright (c) 2026 T3
// Tools Inc.); see THIRD_PARTY_NOTICES.md. Changed: the message points at
// Bonfire's Tooltip primitive.
import { defineRule } from "@oxlint/plugins";

const INTRINSIC_ELEMENT = /^[a-z]/u;

// On these the title attribute names embedded content for screen readers
// (and is not a reliable hover tooltip), so Tooltip does not replace it.
const TITLE_IS_AN_ACCESSIBLE_NAME = new Set(["embed", "frame", "iframe", "math", "object"]);

export default defineRule({
  meta: {
    type: "problem",
    docs: {
      description:
        "Disallow the native title attribute as a tooltip on HTML elements; use the Tooltip primitive.",
    },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (node.name.type !== "JSXIdentifier") return;
        if (!INTRINSIC_ELEMENT.test(node.name.name)) return;
        if (TITLE_IS_AN_ACCESSIBLE_NAME.has(node.name.name)) return;
        for (const attribute of node.attributes) {
          if (attribute.type !== "JSXAttribute") continue;
          if (attribute.name.type !== "JSXIdentifier" || attribute.name.name !== "title") continue;
          context.report({
            node: attribute,
            message:
              "Do not use the native title attribute as a tooltip: it never shows on touch screens. Use <Tooltip> from @/ui/Tooltip (docs/web-ui.md).",
          });
        }
      },
    };
  },
});
