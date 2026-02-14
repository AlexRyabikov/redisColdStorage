import { useEffect, useMemo, useRef, useState } from "react";

const apiPort = import.meta.env.VITE_API_PORT || "18080";
const API_BASE =
  import.meta.env.VITE_API_URL ||
  `${window.location.protocol}//${window.location.hostname}:${apiPort}`;
const BATCH_SIZE = 20;
const FLUSH_MS = 500;
const REFRESH_MS = 1500;

export default function App() {
  const [userId, setUserId] = useState("demo-user");
  const [committedGold, setCommittedGold] = useState(0);
  const [committedClicks, setCommittedClicks] = useState(0);
  const [pendingClicks, setPendingClicks] = useState(0);
  const [pendingGold, setPendingGold] = useState(0);
  const [status, setStatus] = useState("idle");
  const [totalSentEvents, setTotalSentEvents] = useState(0);

  const bufferedClicks = useRef(0);

  const totalGold = useMemo(() => committedGold + pendingGold, [committedGold, pendingGold]);
  const totalClicks = useMemo(() => committedClicks + pendingClicks, [committedClicks, pendingClicks]);

  const tap = () => {
    bufferedClicks.current += 1;
    setPendingClicks((v) => v + 1);
    setPendingGold((v) => v + 1);
  };

  const pushBatch = async () => {
    if (bufferedClicks.current <= 0) {
      return;
    }

    const clicks = bufferedClicks.current;
    bufferedClicks.current = 0;
    setStatus("sending");

    try {
      const response = await fetch(`${API_BASE}/events/batch`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ userId, clicks }),
      });
      if (!response.ok) {
        throw new Error(`batch failed with status ${response.status}`);
      }
      setTotalSentEvents((v) => v + clicks);
      setStatus("ok");
    } catch (error) {
      bufferedClicks.current += clicks;
      setStatus("error");
    }
  };

  const fetchState = async () => {
    try {
      const response = await fetch(`${API_BASE}/state/${encodeURIComponent(userId)}`);
      if (!response.ok) {
        throw new Error(`state failed with status ${response.status}`);
      }

      const data = await response.json();
      setCommittedGold(data.committedGold ?? 0);
      setCommittedClicks(data.committedClicks ?? 0);
      setPendingGold(data.pendingGold ?? 0);
      setPendingClicks(data.pendingClicks ?? 0);
    } catch (error) {
      setStatus("error");
    }
  };

  useEffect(() => {
    fetchState();
    const timer = setInterval(fetchState, REFRESH_MS);
    return () => clearInterval(timer);
  }, [userId]);

  useEffect(() => {
    const timer = setInterval(pushBatch, FLUSH_MS);
    return () => clearInterval(timer);
  }, [userId]);

  useEffect(() => {
    if (bufferedClicks.current >= BATCH_SIZE) {
      pushBatch();
    }
  });

  return (
    <main className="page">
      <section className="card">
        <p className="eyebrow">Hot/Cold Storage Demo</p>
        <h1>Redis Delta Buffer + Postgres Commit</h1>

        <label className="userRow">
          <span>User ID</span>
          <input value={userId} onChange={(e) => setUserId(e.target.value.trim() || "demo-user")} />
        </label>

        <button className="tapButton" onClick={tap}>
          +1 Tap
        </button>

        <div className="stats">
          <p>
            Total Gold: <strong>{totalGold}</strong>
          </p>
          <p>
            Total Clicks: <strong>{totalClicks}</strong>
          </p>
          <p>
            Pending in Redis: <strong>{pendingClicks}</strong>
          </p>
          <p>
            Committed in Postgres: <strong>{committedClicks}</strong>
          </p>
          <p>
            Sent in Batches: <strong>{totalSentEvents}</strong>
          </p>
          <p>
            Status: <strong className={`status ${status}`}>{status}</strong>
          </p>
        </div>
      </section>
    </main>
  );
}
