import { useEffect, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";
import { Icon, type IconName } from "./icons";

export const cx = (...parts: (string | false | undefined)[]) => parts.filter(Boolean).join(" ");

type IconButtonProps = Omit<ButtonHTMLAttributes<HTMLButtonElement>, "children"> & {
  icon: IconName;
  label: string;
  tone?: "default" | "primary" | "danger";
  size?: 40 | 44;
  wide?: boolean;
};

export function IconButton({ icon, label, tone = "default", size = 40, wide, className, ...rest }: IconButtonProps) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={cx(
        "inline-flex shrink-0 items-center justify-center rounded-[10px] border font-semibold",
        size === 44 ? "h-11" : "h-10",
        !wide && (size === 44 ? "w-11" : "w-10"),
        tone === "primary" ? "border-transparent bg-accent text-on" : "border-line bg-surface",
        tone === "danger" && "text-err",
        className,
      )}
      {...rest}
    >
      <Icon name={icon} />
    </button>
  );
}

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return <section className={cx("glass-card", className)}>{children}</section>;
}

export function Pill({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <span className={cx("inline-flex items-center gap-1.5 rounded-full bg-soft px-2.5 py-0.5 text-xs font-semibold text-accent", className)}>
      {children}
    </span>
  );
}

export function Toggle({ on, label, onChange }: { on: boolean; label: string; onChange: (v: boolean) => void }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      onClick={() => onChange(!on)}
      className={cx("flex h-6 w-10 shrink-0 rounded-full border-0 p-[3px] md:h-6", on ? "justify-end bg-accent" : "bg-line")}
    >
      <i className="block size-[18px] rounded-full bg-white" />
    </button>
  );
}

export function Segmented<T extends string>({
  value,
  options,
  label,
  onChange,
}: {
  value: T;
  options: { value: T; label: string; icon: IconName }[];
  label: string;
  onChange: (v: T) => void;
}) {
  return (
    <div role="group" aria-label={label} className="inline-flex overflow-hidden rounded-[10px] border border-line">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={value === o.value}
          aria-label={o.label}
          title={o.label}
          onClick={() => onChange(o.value)}
          className={cx("flex h-9 w-10 items-center justify-center border-0", value === o.value ? "bg-accent text-on" : "bg-transparent text-muted")}
        >
          <Icon name={o.icon} size={16} />
        </button>
      ))}
    </div>
  );
}

export function Row({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cx("flex min-h-12 items-center gap-3 border-t border-line px-4 py-2.5", className)}>{children}</div>;
}

export function Heading({ children }: { children: ReactNode }) {
  return <div className="text-[11px] font-bold uppercase tracking-wider text-muted">{children}</div>;
}

export const inputClass = "w-full rounded-[12px] border border-line bg-bg px-3 py-2 text-fg";

export type MenuItem = { label: string; onPick: () => void; danger?: boolean; disabled?: boolean; confirm?: string };

/** A ⋮ button with a short list of actions. One with `confirm` must be pressed twice. */
export function Menu({ label, items }: { label: string; items: MenuItem[] }) {
  const [open, setOpen] = useState(false);
  const [confirming, setConfirming] = useState("");
  const root = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const close = () => {
      setOpen(false);
      setConfirming("");
    };
    const onPointerDown = (e: PointerEvent) => {
      if (e.target instanceof Node && !root.current?.contains(e.target)) close();
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") close();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  return (
    <div className="kebab" ref={root}>
      <button
        type="button"
        className="round-btn"
        aria-label={label}
        title={label}
        aria-expanded={open}
        onClick={() => {
          setOpen((v) => !v);
          setConfirming("");
        }}
      >
        <Icon name="more" className="rotate-90" />
      </button>
      {open && (
        <div className="kebab-list">
          {items.map((item) => (
            <button
              key={item.label}
              type="button"
              className={cx(item.danger && "danger")}
              disabled={item.disabled}
              onClick={() => {
                if (item.confirm && confirming !== item.label) {
                  setConfirming(item.label);
                  return;
                }
                setOpen(false);
                setConfirming("");
                item.onPick();
              }}
            >
              {confirming === item.label ? item.confirm : item.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
