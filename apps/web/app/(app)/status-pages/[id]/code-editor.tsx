"use client";

import { css } from "@codemirror/lang-css";
import { html } from "@codemirror/lang-html";
import CodeMirror, { EditorView } from "@uiw/react-codemirror";
import { useTheme } from "next-themes";
import { useMemo } from "react";

const LANGUAGES = { css, html };

// The code editor of the Custom CSS and HTML tabs: CSS or HTML with syntax
// highlighting, in the app's light or dark theme. It is loaded only when a
// tab is used.
export default function CodeEditor({
  language,
  value,
  onChange,
  onBlur,
  labelledBy,
  describedBy,
  invalid,
  minHeight = "16rem",
}: {
  language: keyof typeof LANGUAGES;
  value: string;
  onChange: (value: string) => void;
  onBlur: () => void;
  labelledBy: string;
  describedBy: string | undefined;
  invalid: boolean;
  minHeight?: string;
}) {
  const { resolvedTheme } = useTheme();
  const extensions = useMemo(
    () => [
      LANGUAGES[language](),
      EditorView.lineWrapping,
      // The editable element is what assistive technology reads.
      EditorView.contentAttributes.of({
        "aria-labelledby": labelledBy,
        ...(describedBy ? { "aria-describedby": describedBy } : {}),
        ...(invalid ? { "aria-invalid": "true" } : {}),
      }),
    ],
    [language, labelledBy, describedBy, invalid],
  );

  return (
    <CodeMirror
      value={value}
      onChange={onChange}
      onBlur={onBlur}
      extensions={extensions}
      theme={resolvedTheme === "dark" ? "dark" : "light"}
      minHeight={minHeight}
      maxHeight="32rem"
      basicSetup={{ foldGutter: false, highlightActiveLine: false }}
      className="overflow-hidden rounded-md border font-mono text-sm aria-invalid:border-destructive"
      aria-invalid={invalid || undefined}
    />
  );
}
