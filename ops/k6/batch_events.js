import http from "k6/http";
import { check, sleep } from "k6";

const API_BASE = __ENV.API_BASE || "http://localhost:8080";
const USER_POOL = Number(__ENV.USER_POOL || 2000);
const MAX_CLICKS = Number(__ENV.MAX_CLICKS || 25);

export const options = {
  scenarios: {
    steady_load: {
      executor: "ramping-vus",
      startVUs: 0,
      stages: [
        { duration: "20s", target: 50 },
        { duration: "60s", target: 50 },
        { duration: "20s", target: 0 },
      ],
      gracefulRampDown: "10s",
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.01"],
    http_req_duration: ["p(95)<400"],
  },
};

function randomUserId() {
  return `load-user-${Math.floor(Math.random() * USER_POOL)}`;
}

function randomClicks() {
  return 1 + Math.floor(Math.random() * MAX_CLICKS);
}

export default function () {
  const payload = JSON.stringify({
    userId: randomUserId(),
    clicks: randomClicks(),
  });

  const response = http.post(`${API_BASE}/events/batch`, payload, {
    headers: { "Content-Type": "application/json" },
  });

  check(response, {
    "status is 200": (r) => r.status === 200,
  });

  sleep(0.05);
}
