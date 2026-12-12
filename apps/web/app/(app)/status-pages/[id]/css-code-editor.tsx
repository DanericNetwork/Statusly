"use client";

import { css } from "@codemirror/lang-css";
import CodeMirror, { EditorView } from "@uiw/react-codemirror";
import { useTheme } from "next-themes";
import { useMemo } from "react";

// The code editor of the Custom CSS tab: CSS with syntax highlighting, in
// the app's light or dark theme. It is loaded only when the tab is used.
export default function CssCodeEditor({
  value,
  onChange,
  onBlur,
  labelledBy,
  describedBy,
  invalid,
}: {
  value: string;
  onChange: (value: string) => void;
  onBlur: () => void;
  labelledBy: string;
  describedBy: string | undefined;
  invalid: boolean;
}) {
  const { resolvedTheme } = useTheme();
  const extensions = useMemo(
    () => [
      css(),
      EditorView.lineWrapping,
      // The editable element is what assistive technology reads.
      EditorView.contentAttributes.of({
        "aria-labelledby": labelledBy,
        ...(describedBy ? { "aria-describedby": describedBy } : {}),
        ...(invalid ? { "aria-invalid": "true" } : {}),
      }),
    ],
    [labelledBy, describedBy, invalid],
  );

  return (
    <CodeMirror
      value={value}
      onChange={onChange}
      onBlur={onBlur}
      extensions={extensions}
      theme={resolvedTheme === "dark" ? "dark" : "light"}
      minHeight="16rem"
      maxHeight="32rem"
      basicSetup={{ foldGutter: false, highlightActiveLine: false }}
      className="overflow-hidden rounded-md border font-mono text-sm aria-invalid:border-destructive"
      aria-invalid={invalid || undefined}
    />
  );
}
