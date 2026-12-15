import { createHighlighterCore, type HighlighterCore } from "shiki/core";
import { createJavaScriptRegexEngine } from "shiki/engine/javascript";
import langBash from "shiki/langs/bash.mjs";
import langHtml from "shiki/langs/html.mjs";
import langJavascript from "shiki/langs/javascript.mjs";
import langJson from "shiki/langs/json.mjs";
import themeGithubDark from "shiki/themes/github-dark.mjs";
import themeGithubLight from "shiki/themes/github-light.mjs";

// 仅加载控制台实际用到的四种语言与双主题，使用纯 JS 正则引擎避免打包 Oniguruma WASM 与全量语法进 Go 单二进制。
const SUPPORTED_LANGS = new Set(["html", "javascript", "js", "json", "bash", "sh", "shell", "plaintext", "text"]);

let highlighterPromise: Promise<HighlighterCore> | null = null;

function getHighlighter(): Promise<HighlighterCore> {
  if (!highlighterPromise) {
    highlighterPromise = createHighlighterCore({
      themes: [themeGithubLight, themeGithubDark],
      langs: [langHtml, langJavascript, langJson, langBash],
      engine: createJavaScriptRegexEngine(),
    });
  }
  return highlighterPromise;
}

export interface CodeToTokensOptions {
  lang?: string;
  theme?: string;
  themes?: Record<string, string | undefined>;
  defaultColor?: string | false;
}

export async function codeToTokens(code: string, options: CodeToTokensOptions) {
  const highlighter = await getHighlighter();
  const rawLang = (options.lang ?? "plaintext").toLowerCase();
  const lang = SUPPORTED_LANGS.has(rawLang) ? rawLang : "plaintext";

  if (options.themes) {
    return highlighter.codeToTokens(code, {
      lang,
      themes: {
        light: options.themes.light ?? "github-light",
        dark: options.themes.dark ?? "github-dark",
      },
      defaultColor: options.defaultColor ?? false,
    });
  }

  return highlighter.codeToTokens(code, {
    lang,
    theme: options.theme ?? "github-light",
  });
}
