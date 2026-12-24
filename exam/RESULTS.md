# Results

Written by `go run ./exam score`. What is measured, and why, is in [PROTOCOL.md](PROTOCOL.md).

## One key at a time

### xkcd: 1 keys, 3276 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 5.49 | 1 | 0.10 gaps | 0.12 gaps | 0 of 400 |
| 1.55 x usual gap | 2.14 | 0 | 0.55 gaps | 0.55 gaps | 0 of 400 |
| 1.04 x longest gap | 0.61 | 0 | 1.10 gaps | 1.60 gaps | 0 of 400 |
| mean + 1.45 sigma | 2.14 | 0 | 0.52 gaps | 0.53 gaps | 0 of 400 |

noshow is better here.

### rust: 3 keys, 4419 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 10.41 | 27 | 3.00 gaps | 11.17 gaps | 0 of 400 |
| 3.56 x usual gap | 10.18 | 21 | 2.56 gaps | 3.06 gaps | 0 of 400 |
| 0.90 x longest gap | 0.45 | 5 | 5.51 gaps | 7.98 gaps | 0 of 400 |
| mean + 1.68 sigma | 9.28 | 24 | 1.19 gaps | 3.23 gaps | 0 of 400 |

noshow is worse here.

### linux: 2 keys, 912 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 105.26 | 4 | 0.17 gaps | 0.88 gaps | 0 of 400 |
| 2.53 x usual gap | 103.07 | 3 | 1.53 gaps | 1.62 gaps | 0 of 400 |
| 0.70 x longest gap | 46.05 | 1 | 0.20 gaps | 2.03 gaps | 0 of 400 |
| mean + 1.76 sigma | 101.97 | 1 | 0.46 gaps | 1.80 gaps | 0 of 400 |

noshow is equal here.

### pm25: 1975 keys, 825736 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 4.37 | 3091 | 0.10 gaps | 0.27 gaps | 0 of 400 |
| 1.00 x usual gap | 4.14 | 4177 | 0.00 gaps | 0.00 gaps | 0 of 400 |
| 1.04 x longest gap | 1.04 | 1423 | 1.08 gaps | 8.36 gaps | 11 of 400 |
| mean + 0.89 sigma | 4.33 | 3336 | 0.11 gaps | 0.88 gaps | 0 of 400 |

noshow is equal here.

### ecb: 41 keys, 222107 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 6.03 | 1458 | 0.10 gaps | 0.14 gaps | 0 of 400 |
| 3.07 x usual gap | 3.24 | 1114 | 2.07 gaps | 2.07 gaps | 0 of 400 |
| 1.04 x longest gap | 0.32 | 7 | 4.20 gaps | 4.20 gaps | 3 of 400 |
| mean + 2.14 sigma | 3.76 | 1110 | 2.23 gaps | 2.26 gaps | 1 of 400 |

noshow is better here.

### buoys: 12 keys, 304149 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 0.05 | 68 | 2.00 gaps | 4.00 gaps | 2 of 400 |
| 7.04 x usual gap | 0.02 | 39 | 6.04 gaps | 6.04 gaps | 0 of 400 |
| 1.04 x longest gap | 0.05 | 15 | 1.08 gaps | 38.50 gaps | 175 of 400 |
| mean + 24.53 sigma | 0.04 | 51 | 0.78 gaps | 10.89 gaps | 28 of 400 |

noshow is worse here.

### weather: 12 keys, 66503 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 3.53 | 206 | 1.25 gaps | 11.62 gaps | 6 of 400 |
| 3.07 x usual gap | 1.40 | 214 | 2.07 gaps | 2.07 gaps | 0 of 400 |
| 1.04 x longest gap | 0.14 | 26 | 10.02 gaps | 24.99 gaps | 246 of 400 |
| mean + 4.90 sigma | 3.43 | 154 | 3.88 gaps | 19.00 gaps | 25 of 400 |

noshow is better here.

### In all

- better on 3 data sets out of 7: xkcd, ecb, weather
- equal on 2 data sets out of 7: linux, pm25
- worse on 2 data sets out of 7: rust, buoys

## A quarter of the keys stop at once

All keys together, 20 times each. Numbers are means over the draws, delays are over all keys that were found.

| Data | Keys that stop | Found | Median delay | 9 in 10 within | Healthy keys accused | Separate alarms |
|---|---|---|---|---|---|---|
| pm25 | 352.6 of 1411.8 | 99.9% | 0.10 gaps | 0.27 gaps | 111.15 of 1059.2 | 11 (median), 14 (worst) |
| ecb | 7.8 of 32.3 | 100.0% | 0.10 gaps | 0.14 gaps | 0.00 of 24.4 | 1 (median), 1 (worst) |
