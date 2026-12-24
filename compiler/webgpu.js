// Multiplies big matrices on the graphics card, for loader.js. A program cannot wait
// for the card, but a worker can: it shares the memory of the team for several
// cores, and the page looks there until the result has arrived.
export const webgpu = {
  shader: "$SHADER",

  // These are places in the shared memory, after those of loader.js.
  async worker({ memory, shader }) {
    const JOB = 11, DONE = 12, LIMIT = 14;
    const FAILED = -1, IDLE = 10000;
    const state = new Int32Array(memory.buffer, 0, 16);
    let device, pipeline, params, have = {}, group;
    const usage = GPUBufferUsage;
    // How many pairs of numbers to multiply at once. If a card takes seconds, the
    // system thinks that it hangs.
    const most = 2 ** 32;
    try {
      const adapter = await navigator.gpu?.requestAdapter();
      if (!adapter) throw new Error("this browser offers no graphics card");
      if (adapter.info?.isFallbackAdapter) throw new Error("there is only a simulated graphics card");
      const { maxStorageBufferBindingSize, maxBufferSize } = adapter.limits;
      device = await adapter.requestDevice({ requiredLimits: { maxStorageBufferBindingSize, maxBufferSize } });
      const module = device.createShaderModule({ code: shader });
      pipeline = await device.createComputePipelineAsync({ layout: "auto", compute: { module, entryPoint: "main" } });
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
      have = {};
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

    for (let job = 0; ;) {
      if (Atomics.wait(state, JOB, job, IDLE) === "timed-out") {
        free();
        Atomics.wait(state, JOB, job);
      }
      job = Atomics.load(state, JOB);
      try {
        await multiply();
        Atomics.store(state, DONE, 1);
      } catch (err) {
        console.warn("ritual: the graphics card failed, so the processor goes on:", err);
        free();
        Atomics.store(state, DONE, FAILED);
      }
    }
  },
};
