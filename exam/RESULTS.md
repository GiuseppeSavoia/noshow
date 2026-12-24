# The exam

These are the rules as they were frozen before the data was downloaded, at the commit "The exam is ready, and the rules are frozen". What is measured, and why, is in [PROTOCOL.md](PROTOCOL.md), and so are two mistakes of the scoring program that were corrected afterwards.

## One key at a time

### xkcd: 1 keys, 3276 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 5.49 | 1 | 0.10 gaps | 0.12 gaps | 0 of 400 |
| 1.50 x usual gap | 2.14 | 0 | 0.50 gaps | 0.50 gaps | 0 of 400 |
| 1.00 x longest gap | 0.61 | 0 | 1.01 gaps | 1.51 gaps | 0 of 400 |
| mean + 1.40 sigma | 2.14 | 0 | 0.51 gaps | 0.52 gaps | 0 of 400 |

noshow is better here.

### rust: 3 keys, 4419 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 10.41 | 27 | 3.00 gaps | 11.17 gaps | 0 of 400 |
| 3.50 x usual gap | 10.18 | 21 | 2.50 gaps | 3.00 gaps | 0 of 400 |
| 0.90 x longest gap | 0.45 | 5 | 5.52 gaps | 7.99 gaps | 0 of 400 |
| mean + 1.66 sigma | 10.18 | 24 | 1.17 gaps | 3.20 gaps | 0 of 400 |

noshow is worse here.

### linux: 2 keys, 912 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 105.26 | 4 | 0.17 gaps | 0.88 gaps | 0 of 400 |
| 2.50 x usual gap | 105.26 | 3 | 1.50 gaps | 1.60 gaps | 0 of 400 |
| 0.69 x longest gap | 94.30 | 1 | 0.18 gaps | 1.99 gaps | 0 of 400 |
| mean + 1.74 sigma | 104.17 | 1 | 0.46 gaps | 1.78 gaps | 0 of 400 |

noshow is equal here.

### pm25: 1975 keys, 825736 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 4.37 | 3091 | 0.10 gaps | 0.27 gaps | 0 of 400 |
| 1.00 x usual gap | 4.14 | 4177 | 0.00 gaps | 0.00 gaps | 0 of 400 |
| 1.00 x longest gap | 1.04 | 1424 | 1.01 gaps | 13.05 gaps | 11 of 400 |
| mean + 0.86 sigma | 4.37 | 3342 | 0.11 gaps | 0.85 gaps | 0 of 400 |

noshow is equal here.

### ecb: 41 keys, 222107 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 6.03 | 1458 | 0.10 gaps | 0.14 gaps | 0 of 400 |
| 3.02 x usual gap | 3.24 | 1114 | 2.02 gaps | 2.02 gaps | 0 of 400 |
| 1.00 x longest gap | 0.32 | 7 | 4.02 gaps | 4.02 gaps | 3 of 400 |
| mean + 2.06 sigma | 5.10 | 1110 | 2.17 gaps | 2.20 gaps | 1 of 400 |

noshow is better here.

### buoys: 12 keys, 304149 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 0.05 | 68 | 2.00 gaps | 4.00 gaps | 2 of 400 |
| 7.03 x usual gap | 0.02 | 39 | 6.03 gaps | 6.03 gaps | 0 of 400 |
| 1.00 x longest gap | 0.05 | 15 | 37.13 gaps | never | 166 of 400 |
| mean + 23.59 sigma | 0.05 | 51 | 0.75 gaps | 12.80 gaps | 27 of 400 |

noshow is worse here.

### weather: 12 keys, 66503 arrivals judged

| Rule | Wrong alarms per 1,000 arrivals | Justified alarms | Median delay | 9 in 10 within | Silences missed |
|---|---|---|---|---|---|
| **noshow** | 3.53 | 206 | 1.25 gaps | 14.06 gaps | 6 of 400 |
| 3.02 x usual gap | 1.40 | 214 | 2.02 gaps | 2.02 gaps | 0 of 400 |
| 1.00 x longest gap | 0.14 | 26 | never | never | 246 of 400 |
| mean + 4.80 sigma | 3.52 | 157 | 4.01 gaps | 19.66 gaps | 25 of 400 |

noshow is better here.

### In all

- better on 3 data sets out of 7: xkcd, ecb, weather
- equal on 2 data sets out of 7: linux, pm25
- worse on 2 data sets out of 7: rust, buoys

## A quarter of the keys stop at once

All keys together, 20 times each. Numbers are means over the draws, delays are over all keys that stopped.

| Data | Keys that stop | Found | Median delay | 9 in 10 within | Healthy keys accused | Separate alarms |
|---|---|---|---|---|---|---|
| pm25 | 352.6 of 1411.8 | 99.9% | 0.10 gaps | 0.27 gaps | 111.15 of 1059.2 | 11 (median), 14 (worst) |
| ecb | 7.8 of 32.3 | 100.0% | 0.10 gaps | 0.14 gaps | 0.00 of 24.4 | 1 (median), 1 (worst) |
