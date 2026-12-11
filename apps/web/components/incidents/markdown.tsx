import { cn } from "cn";
import Markdown from "react-markdown";

// The elements a message uses, styled without the typography plugin.
const PROSE = cn(
  "flex flex-col gap-3 text-sm leading-relaxed break-words",
  "[&_a]:underline [&_a]:underline-offset-4",
  "[&_ul]:list-disc [&_ol]:list-decimal [&_ol,&_ul]:flex [&_ol,&_ul]:flex-col [&_ol,&_ul]:gap-1 [&_ol,&_ul]:pl-5",
  "[&_h1,&_h2,&_h3,&_h4,&_h5,&_h6]:font-heading [&_h1,&_h2,&_h3,&_h4,&_h5,&_h6]:font-medium",
  "[&_blockquote]:border-l-2 [&_blockquote]:pl-3 [&_blockquote]:text-muted-foreground",
  "[&_code]:font-mono [&_code]:text-xs [&_:not(pre)>code]:bg-muted [&_:not(pre)>code]:px-1 [&_:not(pre)>code]:py-0.5",
  "[&_pre]:overflow-x-auto [&_pre]:bg-muted [&_pre]:p-3",
  "[&_hr]:border-border",
);

// A message as Markdown. HTML in it shows as text (there is no rehype-raw),
// and react-markdown's default URL check drops links such as javascript:.
export function IncidentMarkdown({ children, className }: { children: string; className?: string }) {
  return (
    <div className={cn(PROSE, className)}>
      <Markdown>{children}</Markdown>
    </div>
  );
}
