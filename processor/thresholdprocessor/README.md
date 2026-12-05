# threshold processor

Drops number data points (gauge and sum) below a per-metric threshold. It can also drop every
`system.pressure.*` metric, for the pipeline that carries the cgroup duplicates of those series. A
metric, scope or resource left empty is removed. Histograms and summaries pass.

## Config reference

| Key | Type | Default | Meaning |
|-----|------|---------|---------|
| `thresholds` | map of metric name to number | empty | Lowest value kept. A point below it is dropped, a point equal to it is kept. Applies to int and double points. A metric with no entry passes. |
| `drop_cgroup_pressure` | bool | `false` | Drops every metric named `system.pressure.*`. Use it in the cgroup pressure pipeline only; the host pipeline leaves it off and keeps the host series. |

Validation fails, naming the key, for an empty metric name, a negative threshold, and a threshold
that is NaN or infinite. An empty config is valid and passes everything.

Linux process table:

```yaml
processors:
  threshold/process:
    thresholds:
      process.memory.usage: 52428800
      process.memory.virtual: 157286400
      process.memory.utilization: 0.02
      process.cpu.utilization: 0.001
      process.cpu.time: 60.0
      process.disk.io: 1048576
```

Windows process table: `process.memory.usage` 52428800 and `process.cpu.utilization` 0.001.
Hourly table: `process.uptime` 1800, so a process up for 1799 s is dropped and 1800 s is kept.

## Migration from OTTL

The component replaces these `filter` processor blocks. The disk I/O row tests `value_int`; the
component compares the value of an int or double point against the same threshold.

```yaml
processors:
  filter/process:
    error_mode: ignore
    metrics:
      datapoint:
        - 'metric.name == "process.memory.usage" and value_double < 52428800.0'
        - 'metric.name == "process.memory.virtual" and value_double < 157286400.0'
        - 'metric.name == "process.memory.utilization" and value_double < 0.02'
        - 'metric.name == "process.cpu.utilization" and value_double < 0.001'
        - 'metric.name == "process.cpu.time" and value_double < 60.0'
        - 'metric.name == "process.disk.io" and value_int < 1048576'
  filter/process_hourly:
    error_mode: ignore
    metrics:
      datapoint:
        - 'metric.name == "process.uptime" and value_double < 1800.0'
  filter/psi_cgroup:
    error_mode: ignore
    metrics:
      metric:
        - 'IsMatch(name, "^system\\.pressure\\.")'
```

Difference from the OTTL: a condition on `value_double` is true for every int point of that metric,
because `value_double` of an int point is 0. The component compares the int value itself.

Keep the OTTL blocks in deployed config until the component is checked against them on your data.
