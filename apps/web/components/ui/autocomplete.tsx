"use client"

import * as React from "react"
import { cn } from "cn"

import { Input } from "@/components/ui/input"
import {
  Popover,
  PopoverAnchor,
  PopoverContent,
} from "@/components/ui/popover"

type AutocompleteProps = Omit<
  React.ComponentProps<"input">,
  "value" | "onChange" | "onSelect" | "list"
> & {
  value: string
  onValueChange: (value: string) => void
  suggestions: readonly string[]
  // Called when a suggestion is picked; by default it becomes the value.
  onSuggestionSelect?: (value: string) => void
}

const MAX_SHOWN = 50

// A text input that offers suggestions under it as you type, in place of
// the browser's <datalist>. Any other value can still be typed. Enter only
// picks a suggestion after the arrow keys moved to one, so it otherwise
// keeps its usual meaning (submitting the form, adding a tag).
function Autocomplete({
  value,
  onValueChange,
  suggestions,
  onSuggestionSelect,
  onKeyDown,
  onFocus,
  onBlur,
  className,
  id,
  ref,
  ...props
}: AutocompleteProps) {
  const ownId = React.useId()
  const listId = `${id ?? ownId}-suggestions`
  const inputRef = React.useRef<HTMLInputElement | null>(null)
  const [open, setOpen] = React.useState(false)
  const [active, setActive] = React.useState(-1)

  const shown = React.useMemo(() => {
    const query = value.trim().toLowerCase()
    return suggestions
      .filter((s) => s !== value && s.toLowerCase().includes(query))
      .slice(0, MAX_SHOWN)
  }, [suggestions, value])
  const expanded = open && shown.length > 0

  const close = () => {
    setOpen(false)
    setActive(-1)
  }
  const pick = (s: string) => {
    if (onSuggestionSelect) onSuggestionSelect(s)
    else onValueChange(s)
    close()
  }

  // Keep the highlighted suggestion in view while moving with the keys.
  React.useEffect(() => {
    if (active < 0) return
    document
      .getElementById(`${listId}-${active}`)
      ?.scrollIntoView({ block: "nearest" })
  }, [active, listId])

  return (
    <Popover open={expanded} onOpenChange={(o) => (o ? setOpen(true) : close())}>
      <PopoverAnchor asChild>
        <Input
          {...props}
          id={id}
          ref={(el) => {
            inputRef.current = el
            if (typeof ref === "function") ref(el)
            else if (ref) ref.current = el
          }}
          value={value}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={expanded}
          aria-controls={expanded ? listId : undefined}
          aria-activedescendant={
            expanded && active >= 0 ? `${listId}-${active}` : undefined
          }
          autoComplete="off"
          className={className}
          onChange={(e) => {
            onValueChange(e.target.value)
            setOpen(true)
            setActive(-1)
          }}
          onFocus={(e) => {
            setOpen(true)
            onFocus?.(e)
          }}
          onBlur={(e) => {
            close()
            onBlur?.(e)
          }}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown" || e.key === "ArrowUp") {
              e.preventDefault()
              if (!expanded) {
                setOpen(true)
                return
              }
              const step = e.key === "ArrowDown" ? 1 : -1
              // -1 is the typed text itself, between the last and first.
              setActive((i) => ((i + 1 + step + shown.length + 1) % (shown.length + 1)) - 1)
              return
            }
            if (e.key === "Enter" && expanded && active >= 0 && active < shown.length) {
              e.preventDefault()
              pick(shown[active])
              return
            }
            if (e.key === "Escape" && expanded) {
              e.preventDefault()
              e.stopPropagation()
              close()
              return
            }
            onKeyDown?.(e)
          }}
        />
      </PopoverAnchor>
      <PopoverContent
        align="start"
        className="max-h-72 w-(--radix-popover-trigger-width) min-w-48 gap-0 overflow-y-auto p-1"
        // The input keeps focus; the list is only pointed at or arrowed through.
        onOpenAutoFocus={(e) => e.preventDefault()}
        onCloseAutoFocus={(e) => e.preventDefault()}
        onInteractOutside={(e) => {
          if (e.target === inputRef.current) e.preventDefault()
        }}
      >
        <ul id={listId} role="listbox">
          {shown.map((s, i) => (
            <li
              key={s}
              id={`${listId}-${i}`}
              role="option"
              aria-selected={i === active}
              data-active={i === active || undefined}
              className={cn(
                "cursor-default truncate rounded-md px-2 py-1.5 text-sm select-none",
                "hover:bg-accent hover:text-accent-foreground data-active:bg-accent data-active:text-accent-foreground"
              )}
              // Keep focus in the input, so blur does not close the list first.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => pick(s)}
            >
              {s}
            </li>
          ))}
        </ul>
      </PopoverContent>
    </Popover>
  )
}

export { Autocomplete }
