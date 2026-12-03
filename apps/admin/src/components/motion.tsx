import { useEffect, useRef, useState, type RefObject } from "react";
import { countUpValue, staggerDelay } from "../lib/motion";

export function reducedMotion() {
  return typeof window === "undefined" || Boolean(window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);
}

/** Only the first populated batch in each container animates; filtering never restarts it. */
export function useStagger(root: RefObject<HTMLElement>) {
  useEffect(() => {
    if (!root.current || reducedMotion()) return;
    const seen = new WeakSet<Element>();
    const decorate = () => {
      root.current?.querySelectorAll("tbody, .metric-strip, .attention-links, .overview-operations, .records-list, .card-grid").forEach(container => {
        if (seen.has(container) || !container.children.length) return;
        seen.add(container);
        Array.from(container.children).forEach((child, index) => {
          const element = child as HTMLElement;
          element.style.setProperty("--z-stagger-delay", `${staggerDelay(index)}ms`);
          element.classList.add("z-stagger-item");
          element.addEventListener("animationend", () => element.classList.remove("z-stagger-item"), { once: true });
        });
      });
    };
    decorate();
    const observer = new MutationObserver(decorate);
    observer.observe(root.current, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [root]);
}

/** Animate only the first value; updates render their final formatted value immediately. */
export function CountUp({ value, format }: { value: number; format: (value: number) => string }) {
  const [frameValue, setFrameValue] = useState(value);
  const initial = useRef(value);
  const [running, setRunning] = useState(false);
  useEffect(() => {
    if (reducedMotion() || !Number.isFinite(value) || value === 0) return;
    let frame = 0;
    const media = window.matchMedia("(prefers-reduced-motion: reduce)");
    const duration = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--z-duration-slow")) || 320;
    const start = performance.now();
    setRunning(true);
    setFrameValue(0);
    const stop = () => { cancelAnimationFrame(frame); setRunning(false); setFrameValue(value); };
    const tick = (time: number) => {
      const progress = Math.min(1, (time - start) / duration);
      setFrameValue(countUpValue(value, progress));
      if (progress < 1 && !media.matches) frame = requestAnimationFrame(tick);
      else stop();
    };
    frame = requestAnimationFrame(tick);
    media.addEventListener("change", stop);
    return () => { cancelAnimationFrame(frame); media.removeEventListener("change", stop); };
    // The first mounted value alone counts up. A changed value skips motion.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const final = format(value);
  return <span className="z-count-up" aria-label={final}><span className="z-count-up__measure" aria-hidden="true">{final}</span><span aria-hidden="true">{format(running && value === initial.current ? frameValue : value)}</span></span>;
}
