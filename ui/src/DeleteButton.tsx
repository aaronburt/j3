import { useEffect, useState } from "react";
import { Icon } from "./icons";
import { cx } from "./ui";

// Two-step delete: the first click arms the button, the second confirms.
export function DeleteButton({ onConfirm }: { onConfirm: () => void }) {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const t = window.setTimeout(() => setArmed(false), 3000);
    return () => window.clearTimeout(t);
  }, [armed]);
  return (
    <button
      type="button"
      className={cx("del", armed && "confirm")}
      aria-label={armed ? "Confirm delete" : "Delete message"}
      title={armed ? "Click again to delete" : "Delete message"}
      onClick={() => {
        if (armed) onConfirm();
        else setArmed(true);
      }}
    >
      <Icon name="trash" size={14} />
      {armed && <span>Delete?</span>}
    </button>
  );
}
