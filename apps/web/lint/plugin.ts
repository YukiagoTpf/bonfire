// Bonfire's own lint rules for apps/web (docs/web-ui.md). Each has a
// deliberately broken sample in lint/samples/ that lint/rules.test.ts
// proves it reports.
import { definePlugin } from "@oxlint/plugins";

import noDecorativeAnimation from "./rules/no-decorative-animation.ts";
import noEmojiIcon from "./rules/no-emoji-icon.ts";
import noNativeTitle from "./rules/no-native-title.ts";
import noStaticStyle from "./rules/no-static-style.ts";
import requireSuppressionReason from "./rules/require-suppression-reason.ts";
import spacingScale from "./rules/spacing-scale.ts";

export default definePlugin({
  meta: { name: "bonfire" },
  rules: {
    "no-decorative-animation": noDecorativeAnimation,
    "no-emoji-icon": noEmojiIcon,
    "no-native-title": noNativeTitle,
    "no-static-style": noStaticStyle,
    "require-suppression-reason": requireSuppressionReason,
    "spacing-scale": spacingScale,
  },
});
