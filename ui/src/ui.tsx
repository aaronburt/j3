import type { ButtonHTMLAttributes, ReactNode } from "react";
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
  return <section className={cx("overflow-hidden rounded-2xl border border-line bg-surface", className)}>{children}</section>;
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

export const inputClass = "w-full rounded-[10px] border border-line bg-surface px-3 py-2.5 text-fg";
