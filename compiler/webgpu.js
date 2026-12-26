// Multiplies big matrices and runs chants with @gpu on the graphics card, for loader.js. A program cannot wait
// for the card, but a worker can: it shares the memory of the team for several
// cores, and the page looks there until the result has arrived.
export const webgpu = {
  shader: "$SHADER",
  chant: "$CHANT", // what the shaders of chants with @gpu have in common

  // These are places in the shared memory, after those of loader.js.
  async worker({ memory, shader, library, chants, shown }) {
    const JOB = 11, DONE = 12, CHANT = 13, LIMIT = 14, BEAT = 15;
    const FAILED = -1, REFUSED = 2, IDLE = 10000;
    const state = new Int32Array(memory.buffer, 0, 16);
    let device, lost, pipeline, params, programs, have = {}, group;
    let lists = [], spare = []; // buffers that a program keeps between chants, by number, and unused ones
    const usage = GPUBufferUsage;
    // How many pairs of numbers to multiply at once. If a card takes seconds, the
    // system thinks that it hangs.
    const most = 2 ** 32;
    try {
      const adapter = await navigator.gpu?.requestAdapter();
      if (!adapter) throw new Error("this browser offers no graphics card");
      if (adapter.info?.isFallbackAdapter) throw new Error("there is only a simulated graphics card");
      const { maxStorageBufferBindingSize, maxBufferSize, maxStorageBuffersPerShaderStage } = adapter.limits;
      device = await adapter.requestDevice({ requiredLimits: { maxStorageBufferBindingSize, maxBufferSize, maxStorageBuffersPerShaderStage } });
      device.lost.then(() => (lost = true));
      const compile = (code) => device.createComputePipelineAsync({ layout: "auto", compute: { module: device.createShaderModule({ code }), entryPoint: "main" } });
      if (shader) pipeline = await compile(shader);
      programs = await Promise.all(chants.map(({ code }) => compile(library + code).then((pipeline) => ({ pipeline, rate: 0 }), (err) => {
        console.warn("ritual: the graphics card cannot do a chant with @gpu:", err);
      })));
      params = device.createBuffer({ size: 16, usage: usage.UNIFORM | usage.COPY_DST });
      Atomics.store(state, LIMIT, Math.min(maxStorageBufferBindingSize, maxBufferSize, 2 ** 30));
    } catch (err) {
      postMessage(String(err?.message ?? err));
      return;
    }
    postMessage("");

    // A buffer stays for the next job, unless there is none for a while.
    const buffer = (name, size, flags) => {
      if (have[name]?.size >= size) return have[name];
      have[name]?.destroy();
      group = null;
      const room = Math.min(Math.ceil(size / 65536) * 65536, Atomics.load(state, LIMIT) & ~15);
      return have[name] = device.createBuffer({ size: Math.max(room, size), usage: flags });
    };
    const free = () => {
      for (const b of Object.values(have)) b.destroy();
      for (const b of spare) b.destroy();
      have = {};
      spare = [];
      group = null;
    };

    // The shader wants rows that are filled up to a multiple of 4 numbers.
    const wide = (n, by = 4) => Math.ceil(n / by) * by;
    const fill = (from, rows, cols, wide) => {
      const filled = new Float32Array(rows * wide);
      for (let r = 0; r < rows; r++) filled.set(from.subarray(r * cols, (r + 1) * cols), r * wide);
      return filled;
    };

    async function multiply() {
      const [atA, atB, atC, rows, k, cols] = state.subarray(4);
      const sizes = [rows * wide(k) * 4, k * wide(cols, 8) * 4, rows * wide(cols) * 4];
      device.pushErrorScope("validation");
      device.pushErrorScope("out-of-memory");
      const a = buffer("a", sizes[0], usage.STORAGE | usage.COPY_DST);
      const b = buffer("b", sizes[1], usage.STORAGE | usage.COPY_DST);
      const c = buffer("c", sizes[2], usage.STORAGE | usage.COPY_SRC);
      const back = buffer("back", sizes[2], usage.MAP_READ | usage.COPY_DST);
      group ??= device.createBindGroup({
        layout: pipeline.getBindGroupLayout(0),
        entries: [a, b, c, params].map((buffer, binding) => ({ binding, resource: { buffer } })),
      });
      if (k % 4) device.queue.writeBuffer(a, 0, fill(new Float32Array(memory.buffer, atA, rows * k), rows, k, wide(k)));
      else device.queue.writeBuffer(a, 0, memory.buffer, atA, sizes[0]);
      device.queue.writeBuffer(b, 0, memory.buffer, atB, sizes[1]);
      const step = Math.max(Math.floor(most / (k * cols) / 32) * 32, 32);
      for (let first = 0; first < rows; first += step) {
        device.queue.writeBuffer(params, 0, new Uint32Array([Math.min(first + step, rows), k, cols, first]));
        const encoder = device.createCommandEncoder();
        const pass = encoder.beginComputePass();
        pass.setPipeline(pipeline);
        pass.setBindGroup(0, group);
        pass.dispatchWorkgroups(Math.ceil(cols / 32), Math.ceil(Math.min(step, rows - first) / 32));
        pass.end();
        if (first + step >= rows) encoder.copyBufferToBuffer(c, 0, back, 0, sizes[2]);
        device.queue.submit([encoder.finish()]);
      }
      const mapped = back.mapAsync(GPUMapMode.READ, 0, sizes[2]);
      const errors = await Promise.all([device.popErrorScope(), device.popErrorScope(), mapped.then(() => null, (err) => err)]);
      const error = errors.find(Boolean);
      if (error) throw error;
      const from = new Float32Array(back.getMappedRange(0, sizes[2]));
      const to = new Float32Array(memory.buffer, atC, rows * cols);
      if (cols % 4 === 0) to.set(from);
      else for (let r = 0; r < rows; r++) to.set(from.subarray(r * wide(cols), r * wide(cols) + cols), r * cols);
      back.unmap();
    }

    // For chants, a group is 64 rounds. The first time, nobody knows how long they take.
    const GROUP = 64, CAREFULLY = 256 * GROUP, MOST = 65535 * GROUP, PAUSE = 0.05;
    const roundUp = (n) => Math.max(n + 3, 16) & ~3;

    // A list gets a buffer that is not needed anymore, or a new one.
    const STORAGE = usage.STORAGE | usage.COPY_DST | usage.COPY_SRC;
    const newList = (size) => {
      const i = spare.findIndex((b) => b.size >= size && b.size <= 2 * size + 4096);
      return i < 0 ? device.createBuffer({ size, usage: STORAGE }) : spare.splice(i, 1)[0];
    };
    const put = (b) => {
      spare.push(b);
      if (spare.length > 16) spare.shift().destroy();
    };

    // chant returns whether the card could do it; see chantOnCard in loader.js.
    async function chant(id) {
      const program = programs[id], { words, lists: infos } = chants[id];
      if (!program) return false;
      const job = new Uint32Array(memory.buffer, state[4]);
      const [count, inputsAt, totalsAt, totalsSize, n] = job;
      const known = new Set(job.subarray(5, 5 + n));
      lists.forEach((b, i) => {
        if (known.has(i)) return;
        put(b);
        delete lists[i];
      });
      const parts = infos.map((_, i) => {
        const [slot, size, at, write] = job.subarray(5 + n + 4 * i);
        return { slot, size, at, write, whole: roundUp(size) };
      });
      const outSize = roundUp(4 + totalsSize);
      if (Math.max(outSize, ...parts.map((p) => p.whole)) > Atomics.load(state, LIMIT)) return false;
      device.pushErrorScope("validation");
      device.pushErrorScope("out-of-memory");
      const inputs = buffer("inputs", Math.ceil(words / 4) * 16, usage.UNIFORM | usage.COPY_DST);
      const out = buffer("out", outSize, STORAGE);
      const result = buffer("result", outSize, usage.MAP_READ | usage.COPY_DST);
      const saved = []; // copies of what changes, until the chant has worked
      const undo = () => {
        for (const p of parts) {
          if (p.at) lists[p.slot]?.destroy(), delete lists[p.slot];
        }
        saved.forEach((b, i) => {
          lists[parts[i].slot].destroy();
          lists[parts[i].slot] = b;
        });
      };
      let fine = false;
      try {
        parts.forEach((p, i) => {
          if (p.at) {
            lists[p.slot] ??= newList(p.whole);
            device.queue.writeBuffer(lists[p.slot], 0, memory.buffer, p.at, p.size);
          } else if (p.write) saved[i] = newList(p.whole);
        });
        const buffers = parts.map((p) => lists[p.slot]);
        device.queue.writeBuffer(inputs, 0, memory.buffer, inputsAt, words * 4);
        device.queue.writeBuffer(out, 0, new Uint32Array(1)); // no fault yet
        const whole = [Math.ceil(words / 4) * 16, outSize, ...parts.map((p) => p.whole)];
        const bound = device.createBindGroup({
          layout: program.pipeline.getBindGroupLayout(0),
          entries: [inputs, out, ...buffers].map((buffer, binding) => ({ binding, resource: { buffer, size: whole[binding] } })),
        });
        for (let first = 0; first < count;) {
          const most = program.rate ? Math.max(Math.floor(Math.min(program.rate * PAUSE, MOST) / GROUP) * GROUP, GROUP) : CAREFULLY;
          const n = Math.min(most, count - first);
          const start = performance.now();
          if (first) device.queue.writeBuffer(inputs, 0, new Uint32Array([first]));
          const encoder = device.createCommandEncoder();
          if (!first) saved.forEach((b, i) => encoder.copyBufferToBuffer(buffers[i], 0, b, 0, parts[i].whole));
          const pass = encoder.beginComputePass();
          pass.setPipeline(program.pipeline);
          pass.setBindGroup(0, bound);
          pass.dispatchWorkgroups(Math.ceil(n / GROUP));
          pass.end();
          const was = program.rate;
          first += n;
          if (first >= count) encoder.copyBufferToBuffer(out, 0, result, 0, outSize);
          device.queue.submit([encoder.finish()]);
          if (first < count || !was) await device.queue.onSubmittedWorkDone();
          // A few rounds say little, because starting takes time as well.
          const rate = n / ((performance.now() - start) / 1000 + 1e-6);
          if (!was || first < count) program.rate = Math.min(rate, Math.max(4 * was, 4 * CAREFULLY / PAUSE));
          Atomics.add(state, BEAT, 1);
        }
        const mapped = result.mapAsync(GPUMapMode.READ, 0, outSize);
        const errors = await Promise.all([device.popErrorScope(), device.popErrorScope(), mapped.then(() => null, (err) => err)]);
        const error = errors.find(Boolean);
        if (error) throw error;
        const from = new Uint32Array(result.getMappedRange(0, outSize));
        fine = !from[0];
        if (fine) new Uint32Array(memory.buffer).set(from.subarray(1, 1 + totalsSize / 4), totalsAt / 4);
        result.unmap();
      } finally {
        if (fine) saved.forEach(put);
        else undo();
      }
      return fine;
    }

    // read copies a list back to the program.
    async function read() {
      const [slot, size, at] = new Uint32Array(memory.buffer, state[4], 3);
      if (!size) return;
      const back = buffer("result", roundUp(size), usage.MAP_READ | usage.COPY_DST);
      device.pushErrorScope("validation");
      const encoder = device.createCommandEncoder();
      encoder.copyBufferToBuffer(lists[slot], 0, back, 0, roundUp(size));
      device.queue.submit([encoder.finish()]);
      const mapped = back.mapAsync(GPUMapMode.READ, 0, roundUp(size));
      const errors = await Promise.all([device.popErrorScope(), mapped.then(() => null, (err) => err)]);
      const error = errors.find(Boolean);
      if (error) throw error;
      new Uint32Array(memory.buffer).set(new Uint32Array(back.getMappedRange(0, size)), at / 4);
      back.unmap();
    }

    // Pictures go to the page as they are, without the memory of the program. The page only
    // takes them when the program has a break, so all but the last few are skipped.
    let screen, view, painter, waiting, sent = 0;
    const seen = new Int32Array(shown);
    const send = () => {
      if (!waiting || sent - Atomics.load(seen, 0) >= 3) return;
      sent++;
      postMessage(waiting, [waiting.picture]);
      waiting = null;
    };
    async function show() {
      const [slot, wide, high, number] = new Uint32Array(memory.buffer, state[4], 4);
      if (Math.max(wide, high) > device.limits.maxTextureDimension2D) return false;
      const format = navigator.gpu.getPreferredCanvasFormat();
      const fresh = !painter;
      device.pushErrorScope("validation");
      if (screen?.width !== wide || screen.height !== high) {
        screen = new OffscreenCanvas(wide, high);
        view = screen.getContext("webgpu");
        view.configure({ device, format, alphaMode: "opaque" });
      }
      if (!painter) {
        const module = device.createShaderModule({ code: `
          @group(0) @binding(0) var<storage, read> pixels: array<vec4f>;
          @group(0) @binding(1) var<uniform> size: vec4u;
          @vertex fn corner(@builtin(vertex_index) i: u32) -> @builtin(position) vec4f {
            return vec4f(f32(i & 1u) * 4f - 1f, f32(i >> 1u) * 4f - 1f, 0f, 1f);
          }
          @fragment fn color(@builtin(position) at: vec4f) -> @location(0) vec4f {
            return vec4f(clamp(pixels[u32(at.y) * size.x + u32(at.x)].xyz, vec3f(0f), vec3f(1f)), 1f);
          }` });
        painter = device.createRenderPipeline({ layout: "auto", vertex: { module }, fragment: { module, targets: [{ format }] } });
      }
      device.queue.writeBuffer(params, 0, new Uint32Array([wide, high, 0, 0]));
      const encoder = device.createCommandEncoder();
      const pass = encoder.beginRenderPass({ colorAttachments: [{ view: view.getCurrentTexture().createView(), loadOp: "clear", storeOp: "store" }] });
      pass.setPipeline(painter);
      pass.setBindGroup(0, device.createBindGroup({
        layout: painter.getBindGroupLayout(0),
        entries: [lists[slot], params].map((buffer, binding) => ({ binding, resource: { buffer } })),
      }));
      pass.draw(3);
      pass.end();
      device.queue.submit([encoder.finish()]);
      const picture = screen.transferToImageBitmap();
      // Only the first one waits for this, because it takes a millisecond.
      const check = device.popErrorScope();
      const error = fresh ? await check : void check.then((e) => e && console.warn(`ritual: a picture is missing: ${e.message}`));
      if (error || lost) throw error ?? new Error("it is gone");
      waiting?.picture.close();
      waiting = { picture, number };
      send();
      return true;
    }

    for (let job = 0, since = performance.now(); ;) {
      while (Atomics.wait(state, JOB, job, waiting ? 15 : IDLE) === "timed-out") {
        send();
        if (!waiting && performance.now() - since >= IDLE) {
          free();
          Atomics.wait(state, JOB, job);
          break;
        }
      }
      since = performance.now();
      job = Atomics.load(state, JOB);
      const which = Atomics.load(state, CHANT);
      try {
        const fine = which > 0 ? await chant(which - 1) : which === -2 ? await show() : (await (which ? read() : multiply()), true);
        Atomics.store(state, DONE, fine ? 1 : REFUSED);
      } catch (err) {
        console.warn("ritual: the graphics card failed, so the processor goes on:", err);
        free();
        Atomics.store(state, DONE, which && !lost ? REFUSED : FAILED);
      }
    }
  },
};
