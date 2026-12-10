// Bonfire's own lint rules for apps/web (docs/web-ui.md). Each has a
// deliberately broken sample in lint/rules.test.ts.
import { definePlugin } from "@oxlint/plugins";

import fontWeight from "./rules/font-weight.ts";
import monoNumeral from "./rules/mono-numeral.ts";
import noCoarseSize from "./rules/no-coarse-size.ts";
import noDecorativeAnimation from "./rules/no-decorative-animation.ts";
import noEmojiIcon from "./rules/no-emoji-icon.ts";
import noLegacyShadow from "./rules/no-legacy-shadow.ts";
import noNativeTitle from "./rules/no-native-title.ts";
import noOpacityText from "./rules/no-opacity-text.ts";
import noStaticStyle from "./rules/no-static-style.ts";
import requireSuppressionReason from "./rules/require-suppression-reason.ts";
import spacingScale from "./rules/spacing-scale.ts";
import typeScale from "./rules/type-scale.ts";

export default definePlugin({
  meta: { name: "bonfire" },
  rules: {
    "font-weight": fontWeight,
    "mono-numeral": monoNumeral,
    "no-coarse-size": noCoarseSize,
    "no-decorative-animation": noDecorativeAnimation,
    "no-emoji-icon": noEmojiIcon,
    "no-legacy-shadow": noLegacyShadow,
    "no-native-title": noNativeTitle,
    "no-opacity-text": noOpacityText,
    "no-static-style": noStaticStyle,
    "require-suppression-reason": requireSuppressionReason,
    "spacing-scale": spacingScale,
    "type-scale": typeScale,
  },
});
