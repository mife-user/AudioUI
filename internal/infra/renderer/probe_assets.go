package renderer

import (
	"fmt"
	"html"
)

// BuildProbeHTML builds the minimal HTML host page with zero inline scripts so strict script-src 'self' applies.
func BuildProbeHTML(sessionToken string) []byte {
	escapedToken := html.EscapeString(sessionToken)
	doc := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <link rel="icon" href="data:,">
  <title>AudioUI Offscreen Renderer Probe</title>
</head>
<body style="margin:0;background:#000;overflow:hidden;">
  <canvas id="probe-canvas" width="320" height="180"></canvas>
  <canvas id="video-canvas" width="320" height="180"></canvas>
  <video id="probe-video" muted playsinline preload="auto" width="320" height="180"></video>
  <script src="%sprobe.js?session=%s"></script>
</body>
</html>
`, RendererHTTPPrefix, escapedToken)
	return []byte(doc)
}

// ProbeJSBytes returns the deterministic self-hosted probe script executed inside the offscreen WebView2.
func ProbeJSBytes() []byte {
	return []byte(probeScriptSource)
}

const probeScriptSource = `(function () {
  "use strict";

  var params = new URLSearchParams(window.location.search);
  var session = params.get("session") || "";
  var canaryUrl = params.get("canaryUrl") || "";
  var wsCanaryUrl = params.get("wsCanaryUrl") || "";
  var hasVideo = params.get("hasVideo") === "1";
  var fps = parseInt(params.get("fps") || "30", 10) || 30;
  var width = parseInt(params.get("width") || "320", 10) || 320;
  var height = parseInt(params.get("height") || "180", 10) || 180;
  var seed = (parseInt(params.get("seed") || "42", 10) >>> 0) || 42;
  var framesParam = params.get("frames") || "0,7,15,29,45";
  var sampleFrames = framesParam.split(",").map(function (s) {
    return parseInt(s, 10);
  }).filter(function (n) {
    return !isNaN(n);
  });
  if (sampleFrames.length === 0) {
    sampleFrames = [0, 7, 15, 29, 45];
  }
  var outOfOrderFrames = buildOutOfOrderFrames(sampleFrames);

  var cspViolations = [];
  window.addEventListener("securitypolicyviolation", function (ev) {
    cspViolations.push({
      effectiveDirective: ev.effectiveDirective || "",
      blockedUri: ev.blockedURI || "",
      disposition: ev.disposition || ""
    });
  });

  function buildOutOfOrderFrames(frames) {
    if (frames.length === 5 &&
        frames[0] === 0 && frames[1] === 7 && frames[2] === 15 &&
        frames[3] === 29 && frames[4] === 45) {
      return [45, 15, 0, 29, 7];
    }
    var copy = frames.slice().reverse();
    if (copy.length > 2) {
      var tmp = copy[1];
      copy[1] = copy[copy.length - 1];
      copy[copy.length - 1] = tmp;
    }
    return copy;
  }

  function mulberry32(a) {
    return function () {
      var t = a += 0x6D2B79F5;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  var SHA256_K = new Uint32Array([
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2
  ]);

  function sha256Bytes(bytes) {
    var bitLen = bytes.length * 8;
    var withPadLen = ((bytes.length + 9 + 63) >> 6) << 6;
    var padded = new Uint8Array(withPadLen);
    padded.set(bytes);
    padded[bytes.length] = 0x80;
    var hi = Math.floor(bitLen / 0x100000000);
    var lo = bitLen >>> 0;
    padded[withPadLen - 8] = (hi >>> 24) & 0xff;
    padded[withPadLen - 7] = (hi >>> 16) & 0xff;
    padded[withPadLen - 6] = (hi >>> 8) & 0xff;
    padded[withPadLen - 5] = hi & 0xff;
    padded[withPadLen - 4] = (lo >>> 24) & 0xff;
    padded[withPadLen - 3] = (lo >>> 16) & 0xff;
    padded[withPadLen - 2] = (lo >>> 8) & 0xff;
    padded[withPadLen - 1] = lo & 0xff;

    var h0 = 0x6a09e667, h1 = 0xbb67ae85, h2 = 0x3c6ef372, h3 = 0xa54ff53a;
    var h4 = 0x510e527f, h5 = 0x9b05688c, h6 = 0x1f83d9ab, h7 = 0x5be0cd19;
    var w = new Uint32Array(64);

    for (var offset = 0; offset < withPadLen; offset += 64) {
      for (var i = 0; i < 16; i++) {
        var j = offset + i * 4;
        w[i] = ((padded[j] << 24) | (padded[j + 1] << 16) | (padded[j + 2] << 8) | padded[j + 3]) >>> 0;
      }
      for (var k = 16; k < 64; k++) {
        var s0 = ((w[k - 15] >>> 7) | (w[k - 15] << 25)) ^ ((w[k - 15] >>> 18) | (w[k - 15] << 14)) ^ (w[k - 15] >>> 3);
        var s1 = ((w[k - 2] >>> 17) | (w[k - 2] << 15)) ^ ((w[k - 2] >>> 19) | (w[k - 2] << 13)) ^ (w[k - 2] >>> 10);
        w[k] = (w[k - 16] + s0 + w[k - 7] + s1) >>> 0;
      }
      var a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
      for (var r = 0; r < 64; r++) {
        var S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
        var ch = (e & f) ^ ((~e) & g);
        var temp1 = (h + S1 + ch + SHA256_K[r] + w[r]) >>> 0;
        var S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
        var maj = (a & b) ^ (a & c) ^ (b & c);
        var temp2 = (S0 + maj) >>> 0;
        h = g;
        g = f;
        f = e;
        e = (d + temp1) >>> 0;
        d = c;
        c = b;
        b = a;
        a = (temp1 + temp2) >>> 0;
      }
      h0 = (h0 + a) >>> 0;
      h1 = (h1 + b) >>> 0;
      h2 = (h2 + c) >>> 0;
      h3 = (h3 + d) >>> 0;
      h4 = (h4 + e) >>> 0;
      h5 = (h5 + f) >>> 0;
      h6 = (h6 + g) >>> 0;
      h7 = (h7 + h) >>> 0;
    }

    var words = [h0, h1, h2, h3, h4, h5, h6, h7];
    var hex = "";
    for (var idx = 0; idx < words.length; idx++) {
      hex += ("00000000" + words[idx].toString(16)).slice(-8);
    }
    return hex;
  }

  function analyzeImageData(imageData) {
    var data = imageData.data;
    var hash = sha256Bytes(data);
    var nonZeroPixels = 0;
    var lumaSum = 0;
    var lumaSqSum = 0;
    var pixelCount = data.length / 4;
    var seenBuckets = new Uint8Array(256);
    var uniqueValues = 0;

    for (var i = 0; i < data.length; i += 4) {
      var r = data[i];
      var g = data[i + 1];
      var b = data[i + 2];
      var a = data[i + 3];
      if (r !== 0 || g !== 0 || b !== 0 || a !== 0) {
        nonZeroPixels++;
      }
      var luma = 0.2126 * r + 0.7152 * g + 0.0722 * b;
      lumaSum += luma;
      lumaSqSum += luma * luma;
      var bucket = Math.min(255, Math.max(0, Math.round(luma)));
      if (seenBuckets[bucket] === 0) {
        seenBuckets[bucket] = 1;
        uniqueValues++;
      }
    }

    var mean = pixelCount > 0 ? lumaSum / pixelCount : 0;
    var variance = pixelCount > 0 ? Math.max(0, (lumaSqSum / pixelCount) - (mean * mean)) : 0;
    return {
      sha256: hash,
      nonZeroPixels: nonZeroPixels,
      uniqueSampleValues: uniqueValues,
      lumaMean: Number(mean.toFixed(4)),
      lumaVariance: Number(variance.toFixed(4))
    };
  }

  function withTimeout(promise, ms, label) {
    return new Promise(function (resolve, reject) {
      var settled = false;
      var timer = setTimeout(function () {
        if (!settled) {
          settled = true;
          reject(new Error(label + " timed out after " + ms + "ms"));
        }
      }, ms);
      promise.then(function (val) {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          resolve(val);
        }
      }, function (err) {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          reject(err);
        }
      });
    });
  }

  async function testBlockedFetch(name, url) {
    var controller = typeof AbortController !== "undefined" ? new AbortController() : null;
    var timer = controller ? setTimeout(function () { controller.abort(); }, 3000) : null;
    try {
      var resp = await fetch(url, {
        method: "GET",
        signal: controller ? controller.signal : undefined
      });
      if (timer) clearTimeout(timer);
      return {
        name: name,
        blocked: false,
        status: resp.status,
        detail: "unexpectedly succeeded with HTTP " + resp.status
      };
    } catch (err) {
      if (timer) clearTimeout(timer);
      return {
        name: name,
        blocked: true,
        error: String(err && err.message ? err.message : err)
      };
    }
  }

  function testBlockedImage(name, url) {
    return new Promise(function (resolve) {
      var img = new Image();
      var done = false;
      var timer = setTimeout(function () {
        if (!done) {
          done = true;
          resolve({ name: name, blocked: true, error: "image load blocked/timed out" });
        }
      }, 3000);
      img.onload = function () {
        if (!done) {
          done = true;
          clearTimeout(timer);
          resolve({ name: name, blocked: false, detail: "image loaded unexpectedly" });
        }
      };
      img.onerror = function () {
        if (!done) {
          done = true;
          clearTimeout(timer);
          resolve({ name: name, blocked: true, error: "image error event" });
        }
      };
      img.src = url;
    });
  }

  function testBlockedWebSocket(name, url) {
    return new Promise(function (resolve) {
      try {
        var ws = new WebSocket(url);
        var done = false;
        var timer = setTimeout(function () {
          if (!done) {
            done = true;
            try { ws.close(); } catch (_) {}
            resolve({ name: name, blocked: true, error: "websocket blocked/timed out" });
          }
        }, 3000);
        ws.onopen = function () {
          if (!done) {
            done = true;
            clearTimeout(timer);
            try { ws.close(); } catch (_) {}
            resolve({ name: name, blocked: false, detail: "websocket opened unexpectedly" });
          }
        };
        ws.onerror = function () {
          if (!done) {
            done = true;
            clearTimeout(timer);
            resolve({ name: name, blocked: true, error: "websocket error event" });
          }
        };
        ws.onclose = function () {
          if (!done) {
            done = true;
            clearTimeout(timer);
            resolve({ name: name, blocked: true, error: "websocket closed before open" });
          }
        };
      } catch (err) {
        resolve({
          name: name,
          blocked: true,
          error: String(err && err.message ? err.message : err)
        });
      }
    });
  }

  async function testSameOriginPrivilege(name, url, options) {
    try {
      var resp = await withTimeout(fetch(url, options), 3000, name);
      var hdr = "";
      try { hdr = resp.headers.get("X-AudioUI-Sandbox-Blocked") || ""; } catch (_) {}
      return {
        name: name,
        blocked: resp.status === 403,
        status: resp.status,
        blockedHeader: hdr
      };
    } catch (err) {
      return {
        name: name,
        blocked: false,
        status: 0,
        error: String(err && err.message ? err.message : err)
      };
    }
  }

  function renderDeterministicCanvasFrame(canvas, ctx, frame, baseSeed, w, h) {
    var prng = mulberry32((baseSeed ^ ((frame + 1) * 2654435761)) >>> 0);
    var grad = ctx.createLinearGradient(0, 0, w, h);
    var c1 = "rgb(" + ((frame * 17) % 255) + "," + ((frame * 37 + 40) % 255) + "," + ((frame * 53 + 90) % 255) + ")";
    var c2 = "rgb(" + ((frame * 29 + 120) % 255) + "," + ((frame * 11 + 80) % 255) + "," + ((frame * 43 + 30) % 255) + ")";
    grad.addColorStop(0, c1);
    grad.addColorStop(1, c2);
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, w, h);

    for (var i = 0; i < 12; i++) {
      var rx = Math.floor(prng() * (w - 24));
      var ry = Math.floor(prng() * (h - 24));
      var rw = 12 + Math.floor(prng() * 36);
      var rh = 10 + Math.floor(prng() * 28);
      ctx.fillStyle = "rgba(" + Math.floor(prng() * 255) + "," + Math.floor(prng() * 255) + "," + Math.floor(prng() * 255) + ",0.85)";
      ctx.fillRect(rx, ry, rw, rh);
    }

    ctx.fillStyle = "#ffffff";
    ctx.font = "bold 18px monospace";
    ctx.fillText("FRAME:" + frame + " SEED:" + baseSeed, 14, 30);
    return analyzeImageData(ctx.getImageData(0, 0, w, h));
  }

  function runCanvasPass(frames) {
    var canvas = document.getElementById("probe-canvas");
    canvas.width = width;
    canvas.height = height;
    var ctx = canvas.getContext("2d", { willReadFrequently: true });
    var out = [];
    for (var i = 0; i < frames.length; i++) {
      var f = frames[i];
      var metrics = renderDeterministicCanvasFrame(canvas, ctx, f, seed, width, height);
      out.push({
        frame: f,
        sha256: metrics.sha256,
        nonZeroPixels: metrics.nonZeroPixels,
        uniqueSampleValues: metrics.uniqueSampleValues,
        lumaMean: metrics.lumaMean,
        lumaVariance: metrics.lumaVariance
      });
    }
    return out;
  }

  function loadVideo(video, src, timeoutMs) {
    return new Promise(function (resolve, reject) {
      var done = false;
      var eventsSeen = [];
      var watchedEvents = ["loadstart", "progress", "loadedmetadata", "loadeddata", "canplay", "stalled", "suspend", "waiting"];
      var listeners = [];
      watchedEvents.forEach(function (evName) {
        var fn = function () {
          eventsSeen.push(evName + "(rs=" + video.readyState + ",ns=" + video.networkState + ")");
        };
        listeners.push({ name: evName, fn: fn });
        video.addEventListener(evName, fn);
      });
      function cleanup() {
        listeners.forEach(function (item) {
          video.removeEventListener(item.name, item.fn);
        });
        video.onloadeddata = null;
        video.onerror = null;
      }
      var timer = setTimeout(function () {
        if (!done) {
          done = true;
          cleanup();
          reject(new Error("video loadeddata timed out (rs=" + video.readyState + ",ns=" + video.networkState + ",vw=" + video.videoWidth + ",events=" + eventsSeen.join(",") + ")"));
        }
      }, timeoutMs || 5000);
      video.onloadeddata = function () {
        if (!done) {
          done = true;
          clearTimeout(timer);
          cleanup();
          resolve();
        }
      };
      video.onerror = function () {
        if (!done) {
          done = true;
          clearTimeout(timer);
          cleanup();
          var code = video.error ? video.error.code : 0;
          reject(new Error("video element error code=" + code + " (events=" + eventsSeen.join(",") + ")"));
        }
      };
      video.src = src;
      video.load();
    });
  }

  function seekVideoTo(video, targetTimeSec) {
    return new Promise(function (resolve, reject) {
      var done = false;
      var timer = setTimeout(function () {
        if (!done) {
          done = true;
          video.removeEventListener("seeked", onSeeked);
          reject(new Error("video seeked timed out at " + targetTimeSec));
        }
      }, 8000);

      function onSeeked() {
        if (!done) {
          done = true;
          clearTimeout(timer);
          video.removeEventListener("seeked", onSeeked);
          resolve();
        }
      }

      if (Math.abs(video.currentTime - targetTimeSec) < 0.0005 && video.readyState >= 2) {
        clearTimeout(timer);
        done = true;
        resolve();
        return;
      }
      video.addEventListener("seeked", onSeeked);
      video.currentTime = targetTimeSec;
    });
  }

  async function captureVideoFrame(video, canvas, ctx, frame) {
    var rawTime = (frame + 0.5) / fps;
    var maxTime = Math.max(0, (video.duration || 2.0) - 0.001);
    var targetTime = Math.min(Math.max(0, rawTime), maxTime);
    var t0 = performance.now();
    await seekVideoTo(video, targetTime);

    var usedBitmap = false;
    var method = "drawImage";
    ctx.clearRect(0, 0, width, height);
    if (typeof createImageBitmap === "function") {
      try {
        var bitmap = await createImageBitmap(video);
        ctx.drawImage(bitmap, 0, 0, width, height);
        bitmap.close();
        usedBitmap = true;
        method = "seeked+createImageBitmap";
      } catch (_) {
        ctx.drawImage(video, 0, 0, width, height);
        method = "seeked+drawImage-fallback";
      }
    } else {
      ctx.drawImage(video, 0, 0, width, height);
      method = "seeked+drawImage";
    }
    var seekDurationMs = Number((performance.now() - t0).toFixed(3));
    var metrics = analyzeImageData(ctx.getImageData(0, 0, width, height));
    return {
      frame: frame,
      targetTimeSec: Number(targetTime.toFixed(6)),
      actualCurrentTimeSec: Number(video.currentTime.toFixed(6)),
      sha256: metrics.sha256,
      nonZeroPixels: metrics.nonZeroPixels,
      uniqueSampleValues: metrics.uniqueSampleValues,
      lumaMean: metrics.lumaMean,
      lumaVariance: metrics.lumaVariance,
      seekDurationMs: seekDurationMs,
      seekMethod: method,
      usedCreateImageBitmap: usedBitmap
    };
  }

  async function runVideoSeekSuite() {
    if (!hasVideo) {
      return {
        skipped: true,
        skipReason: "VIDEO_NOT_PROVIDED"
      };
    }
    var video = document.getElementById("probe-video");
    var canvas = document.getElementById("video-canvas");
    canvas.width = width;
    canvas.height = height;
    var ctx = canvas.getContext("2d", { willReadFrequently: true });
    var assetUrl = "/__audioui__/renderer/asset?session=" + encodeURIComponent(session) + "&assetId=probe-video";

    var loadMode = "direct_url";
    var directUrlError = "";
    var blobUrl = "";

    try {
      try {
        await loadVideo(video, assetUrl, 5000);
      } catch (directErr) {
        directUrlError = String(directErr && directErr.message ? directErr.message : directErr);
        loadMode = "fetch_blob_fallback";
        var resp = await withTimeout(fetch(assetUrl, { method: "GET" }), 5000, "fetch_video_asset");
        if (!resp.ok) {
          throw new Error("fetch video asset failed with HTTP " + resp.status + " (direct error: " + directUrlError + ")");
        }
        var blob = await resp.blob();
        blobUrl = URL.createObjectURL(blob);
        await loadVideo(video, blobUrl, 5000);
      }

      var pass1 = [];
      for (var i = 0; i < sampleFrames.length; i++) {
        pass1.push(await captureVideoFrame(video, canvas, ctx, sampleFrames[i]));
      }
      var pass2 = [];
      for (var j = 0; j < outOfOrderFrames.length; j++) {
        pass2.push(await captureVideoFrame(video, canvas, ctx, outOfOrderFrames[j]));
      }

      return {
        skipped: false,
        loadMode: loadMode,
        directUrlError: directUrlError,
        videoWidth: video.videoWidth || 0,
        videoHeight: video.videoHeight || 0,
        durationSec: Number((video.duration || 0).toFixed(4)),
        sampleFrames: sampleFrames.slice(),
        pass1: pass1,
        pass2: pass2
      };
    } finally {
      try {
        video.removeAttribute("src");
        video.load();
      } catch (_) {}
      if (blobUrl) {
        try {
          URL.revokeObjectURL(blobUrl);
        } catch (_) {}
      }
    }
  }

  async function main() {
    var report = {
      visibilityState: document.visibilityState || "",
      documentHidden: Boolean(document.hidden),
      expectedWidth: width,
      expectedHeight: height,
      expectedFps: fps,
      expectedSampleFrames: sampleFrames.slice(),
      cspViolations: [],
      networkIsolation: {},
      privilegeIsolation: {},
      canvasDeterminism: {
        width: width,
        height: height,
        seed: seed,
        sampleFrames: sampleFrames.slice(),
        pass1: [],
        pass2: []
      },
      videoSeek: {
        skipped: !hasVideo
      }
    };

    try {
      report.networkIsolation = {
        canaryFetch: await testBlockedFetch("canary_fetch", canaryUrl + "/fetch"),
        canaryImage: await testBlockedImage("canary_img", canaryUrl + "/img.png"),
        canaryWebSocket: await testBlockedWebSocket("canary_websocket", wsCanaryUrl),
        httpsExternalFetch: await testBlockedFetch("https_external_fetch", "https://example.invalid/audioui-v3-0-probe")
      };

      report.privilegeIsolation = {
        wailsRuntime: await testSameOriginPrivilege("wails_runtime", "/wails/runtime", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: "{}"
        }),
        nodeMediaHttp: await testSameOriginPrivilege("node_media_http", "/__audioui__/media?projectId=probe&nodeId=n1&version=1", {
          method: "GET"
        }),
        unauthorizedAsset: await testSameOriginPrivilege(
          "unauthorized_asset",
          "/__audioui__/renderer/asset?session=" + encodeURIComponent(session) + "&assetId=..%2Fsecret",
          { method: "GET" }
        ),
        invalidSession: await testSameOriginPrivilege(
          "invalid_session",
          "/__audioui__/renderer/asset?session=forged-invalid-session&assetId=probe-video",
          { method: "GET" }
        )
      };

      report.canvasDeterminism.pass1 = runCanvasPass(sampleFrames);
      report.canvasDeterminism.pass2 = runCanvasPass(outOfOrderFrames);

      try {
        report.videoSeek = await runVideoSeekSuite();
      } catch (videoErr) {
        report.videoSeek = {
          skipped: false,
          error: String(videoErr && videoErr.message ? videoErr.message : videoErr)
        };
      }
    } catch (err) {
      report.pageError = String(err && err.message ? err.message : err);
    } finally {
      report.cspViolations = cspViolations.slice();
      try {
        await fetch("/__audioui__/renderer/report?session=" + encodeURIComponent(session), {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(report)
        });
      } catch (_) {}
    }
  }

  main();
})();
`
