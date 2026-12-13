// Adapted from Cindy's scripts/shared/glossary-rules.mjs (Copyright 2026 XD Inc.,
// Apache-2.0). Match Chinese UI literals and leave dynamic values opaque.
const han = /\p{Script=Han}/u;
const mixed = /\p{Script=Han}[a-z0-9]|[a-z0-9]\p{Script=Han}/iu;

// Keep punctuation next to a URL or path visible to the sentence checks.
function prose(text) {
  return text
    .replace(/`[^`\n]+`/g, "{}")
    .replace(/\b[a-z][\w+-]*:\/\/[^\s\p{Script=Han}，。；：！？、「」（）"“”]+/giu,
      url => "{}" + (url.match(/[,;:!?]$/)?.[0] ?? ""))
    .replace(/[\w.+-]+@[\w.-]+/g, "{}")
    .replace(/(?:^|(?<=\s))(?:(?:~|\.{1,2})?\/|[a-z]:\\)[\w./\\-]+|\b[\w-]+\.[a-z]+\b/gi, "{}");
}

function halfWidth(text) {
  const sentence = text.replaceAll("...", "…").replaceAll("{}:{}", "{}").replace(/\{\}\.[a-z]+\b/gi, "{}");
  return /[\p{Script=Han}」）】}][,:;!?.()]|[,:;!?.(]\s*\p{Script=Han}/u.test(sentence) ||
    /[a-z0-9][,:;!?]\s*\{\}|[a-z0-9][!?.]\s*$|[()]\s*$/i.test(sentence);
}

function occurs(text, word, id) {
  // A robot is not a host. A description of the role is not a project name.
  if (id === "computer") text = text.replace(/机器人|机器学习/g, "{}");
  // Commands and tests can run. Session states have their own fixed labels.
  if (id === "working") text = text.replace(/在跑(?=的?命令|单测|(?:最后一轮)?单元测试)/gu, "{}");
  if (id === "new-session") text = text.replace(/打开新会话/g, "{}");
  if (id === "project-keeper") text = text.replace(/(?:工作中|上次|电脑上|各处|各项目)的 Keeper/g, "{}");
  if (!/^[\x20-\x7e]+$/.test(word)) return text.includes(word);
  const escaped = RegExp.escape(word);
  return new RegExp("(?<![a-z0-9_-])" + escaped + "(?![a-z0-9_-])", id === "antigravity" ? "" : "i").test(text);
}

export function checkText({ text, button }, { terms }) {
  const hits = [];
  function report(rule, section, message) {
    hits.push({ rule, message: "ui-guidelines " + section + " " + message });
  }

  const value = prose(text.trim());
  if (/^请(?!求)/.test(value)) report("leading-please", "11.1", "开头去掉「请」，直接写操作。");
  if (/(?<![没未不]\p{Script=Han}{0,3})成功(?!率)/u.test(value)) report("success", "11.5", "写清结果，省去「成功」。");
  if (/暂无|还没有(?!时[，是用则])/.test(value)) report("empty-filler", "11.1", "空状态省去「暂无」「还没有」。");
  if (button && /^(确定|好的|提交|OK)$/i.test(value)) report("bare-button", "11.3", "按钮写动词和对象。");
  if (/\.{3}/.test(value)) report("ellipsis", "11.7", "省略号写作「…」。");
  if (han.test(value)) {
    if (/["“”]/.test(value)) report("quotes", "11.7", "中文引号用「」。");
    if (halfWidth(value)) report("punctuation", "11.7", "中文句内用全角标点。");
    if (mixed.test(value)) report("spacing", "11.7", "中文和英文、数字之间留一个半角空格。");
  }

  for (const term of terms) {
    if (term.alsoAllowed.includes(value)) continue;
    const rule = term.section === "11.9" ? "implementation-word" : "term." + term.id;
    if (term.status === "deprecated" && occurs(value, term.canonical, term.id)) {
      report(rule, term.section, "不用「" + term.canonical + "」。" + (term.notes ?? ""));
    }
    for (const variant of term.forbidden) {
      if (occurs(value, variant.text, term.id)) {
        report(rule, term.section, "不用「" + variant.text + "」。" + variant.reason);
      }
    }
  }
  return hits;
}
