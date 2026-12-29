# OpenTibiaBR - Login Server

[![Version](https://img.shields.io/github/v/release/opentibiabr/login-server)](https://github.com/opentibiabr/login-server/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/opentibiabr/login-server)](https://golang.org/doc/go1.16)
![GitHub repo size](https://img.shields.io/github/repo-size/opentibiabr/login-server)

[![Discord Channel](https://img.shields.io/discord/528117503952551936.svg?style=flat-square&logo=discord)](https://discord.gg/3NxYnyV)
[![GitHub pull request](https://img.shields.io/github/issues-pr/opentibiabr/login-server)](https://github.com/opentibiabr/login-server/pulls)
[![GitHub issues](https://img.shields.io/github/issues/opentibiabr/login-server)](https://github.com/opentibiabr/login-server/issues)


## Project

OpenTibiaBR - Login Server is a free open source login server developed in golang to enable cipclient and [otclient](https://github.com/opentibiabr/otclient) to connect and login to [canary server](https://github.com/opentibiabr/canary).

Current version supports only http login, through `/`, `/login`, or `/login.php` routes.

The project is fully covered by tests and supports multi-platform build.
Every release is available with multi-platform applications for download.

## Builds
| Platform       | Build        |
| :------------- | :----------: |
| MacOS          | [![MacOS Build](https://github.com/opentibiabr/login-server/actions/workflows/ci-build-macos.yml/badge.svg?branch=main)](https://github.com/opentibiabr/login-server/actions/workflows/ci-build-macos.yml)   |
| Ubuntu         | [![Ubuntu Build](https://github.com/opentibiabr/login-server/actions/workflows/ci-build-ubuntu.yml/badge.svg?branch=main)](https://github.com/opentibiabr/login-server/actions/workflows/ci-build-ubuntu.yml) |
| Windows        | [![Windows Build](https://github.com/opentibiabr/login-server/actions/workflows/ci-build-windows.yml/badge.svg?branch=main)](https://github.com/opentibiabr/login-server/actions/workflows/ci-build-windows.yml) |

[![Workflow](https://github.com/opentibiabr/login-server/actions/workflows/ci-multiplat-release.yml/badge.svg)](https://github.com/opentibiabr/login-server/actions/workflows/ci-multiplat-release.yml)

### Getting **Started**

To run it, simply download the latest release and define your environment variables.
You can set environment type as `dev` if you want to use a `.env` file (store it in the same folder of the login server).

You can also download our docker image and apply the environment variables to your container.

**Enviroment Variables**

|       NAME          |            HOW TO USE                |
| :------------------ | :----------------------------------  |
|`MYSQL_DBNAME`       | `database default database name`     |
|`MYSQL_HOST`         | `database host`                      |
|`MYSQL_PORT`         | `database port`                      |
|`MYSQL_PASS`         | `database password`                  |
|`MYSQL_USER`         | `database username`                  |
|`MYSQL_MAX_OPEN_CONNS`| `database pool size, default 10`    |
|`MYSQL_MAX_IDLE_CONNS`| `idle database connections kept, default 5` |
|`ENV_LOG_LEVEL`      | `logrus log level for verbose` [ref](https://pkg.go.dev/github.com/sirupsen/logrus#Level)   |
|`ENV_LOG_FILE`       | `optional extra log file path (not rotated); unset logs to stdout only` |
|`LOGIN_IP`           | `login ip address`                   |
|`LOGIN_HTTP_PORT`    | `login http port`                    |
|`LOGIN_GRPC_PORT`    | `login grpc port`                    |
|`RATE_LIMITER_BURST` | `rate limiter same request burst`    |
|`RATE_LIMITER_RATE`  | `rate limit request per sec per user`|
|`LOGIN_TRUSTED_PROXIES`| `csv of proxy IPs/CIDRs allowed to set X-Forwarded-For; set it behind a reverse proxy, or every client shares the proxy's address` |
|`LOGIN_WEB_SESSION_ORIGIN`| `origin of the page with the client for the browser, as https://play.example.com: its players log in with their session of the website, see Website session; unset is off` |
|`SERVER_IP`          | `game server IP address`             |
|`SERVER_LOCATION`    | `game server location`               |
|`SERVER_NAME`        | `game server name; the official client sends this exact value plus newline before the first world-login packet` |
|`SERVER_PORT`        | `game server game port`              |
|`VOCATIONS`          | `game vocation list csv (a,b,c)`     |
|`LOGIN_FREE_PREMIUM` | `true/false: show accounts without paid time as free premium in the character list; unset follows freePremium in the config.lua of SERVER_PATH. Paid time comes from accounts.lastday` |
|`SERVER_PVP_TYPE`    | `world PvP type in the world list: a worldType name (retro-pvp, pvp, no-pvp, pvp-enforced, retro-pvp-enforced, expert-pvp) or a code 0-4; unset reads worldType from the config.lua of SERVER_PATH, else open PvP` |
|`SERVER_PATH`        | `game server folder; logins read its config.lua each time (serverName, worldType, freePremium) and keep the last good copy if a later read fails` |

**Rate limits**  
`/`, `/login` and `/login.php` give each IP two buckets, both sized by `RATE_LIMITER_RATE` and `RATE_LIMITER_BURST`: one for logins and one shared by the client's public requests (`cacheinfo`, `news`, `newsviewed`, `eventschedule`, `boostedcreature`), so the client's start-up requests never use up the login quota. Malformed or unknown requests count as logins. The JSON body is limited to 16 KiB and read once.

**Failed logins**  
10 failed logins in 15 minutes for one account (or unknown login) from one source lock that pair for the rest of the 15 minutes (`TOO_MANY_LOGIN_ATTEMPTS`, code 4). The source is the client IP, or its /64 for IPv6, so someone guessing a password locks only themselves; the owner still logs in from their own address. A successful login clears its pair.

**Website session**  
A login with an empty email and an empty password asks for the session of the website (ots-web) instead. The browser sends the website's cookie along, `__Host-ots_session`, or `ots_session` when the origin is http. It counts only when the `Origin` of the request is `LOGIN_WEB_SESSION_ORIGIN`, `authType` is `session` (without `SERVER_PATH` the login server cannot read it and takes it as `session`), and the row in `web_sessions` has not expired and was made with the password the account has now. Everything else gets error code 21, "No website session". Only the HTTP side offers this, gRPC does not. The database user needs one right more:

`GRANT SELECT (token_hash, account_id, expires_at, password_digest) ON web_sessions TO ...`

Without that right or the table nobody is logged in this way, and the log says so once.

**Tests**  
`go test ./...`; with `LOGIN_TEST_DSN` set to an empty MariaDB database the conditions of a website session are tried on it too.

**Build**  
`RUN go build -o TARGET_NAME ./src/`, the browser gateway: `go build -o TARGET_NAME ./cmd/browser-gateway`

## Browser gateway
`cmd/browser-gateway` is a second program with its own image (`docker/gateway.Dockerfile`). It lets a client that runs in a browser play: it carries the game's byte stream between a WebSocket at `/play/ws` and the game server. It has no database access.

The game server needs a port that takes connections only from the gateway and requires a PROXY protocol v2 header, which carries the player's address. Never publish that port.

|       NAME          |            HOW TO USE                |
| :------------------ | :----------------------------------  |
|`GATEWAY_BACKEND`    | `host:port of the game server's gateway port, required` |
|`GATEWAY_ALLOWED_ORIGINS`| `csv of the websites that may connect, as https://example.com, required; any other gets 403` |
|`GATEWAY_TRUSTED_PROXIES`| `csv of proxy IPs/CIDRs allowed to set X-Forwarded-For; without it every player behind a proxy has the proxy's address` |
|`GATEWAY_LISTEN`     | `address of the WebSocket, default :8080` |
|`GATEWAY_INTERNAL_LISTEN`| `address of /health and /metrics (Prometheus), default :9090; keep it private` |
|`GATEWAY_MAX_OPEN`   | `open connections in total, default 500` |
|`GATEWAY_MAX_OPEN_PER_IP`| `open connections of one address, default 8` |
|`GATEWAY_MAX_NEW_PER_MINUTE_PER_IP`| `new connections of one address in a minute, default 30` |

The client asks for the subprotocol `binary` and sends only binary frames; a frame is a piece of the stream, not a packet. The gateway closes with 1000 when the game server ended the connection (everything it sent has arrived), 1001 when the gateway stops, 1003 after a text frame, 1008 when a limit refuses the player (the reason names it), 1011 when the connection to the game server broke and 1013 when the game server is not reachable. Players need an IPv4 address, because the game server stores nothing else.

Stopping it takes up to 12 seconds, so give the container a stop timeout above that.

## Docker
`docker pull opentibiabr/login-server:latest`<br><br>
[![Automation](https://img.shields.io/docker/cloud/automated/opentibiabr/login-server)](https://hub.docker.com/r/opentibiabr/login-server)
[![Image Size](https://img.shields.io/docker/image-size/opentibiabr/login-server)](https://hub.docker.com/r/opentibiabr/login-server/tags?page=1&ordering=last_updated)
![Pulls](https://img.shields.io/docker/pulls/opentibiabr/login-server)
[![Build](https://img.shields.io/docker/cloud/build/opentibiabr/login-server)](https://hub.docker.com/r/opentibiabr/login-server/builds)

## Benchmark
There are a few known login versions available. The most common ones are a python login and login.php, from different websites versions.
We've performed a benchmark (code available in benchmark_test.go) where 1k valid requests were performed to the server, locally.
As you can see in the results below, we got up to 10x faster without decreasing the server availability (99.5% is still pretty good in any global standard).

![image](https://user-images.githubusercontent.com/34237492/118380499-7da2f500-b5e2-11eb-9025-eda180d501df.png)

Also, we performed a benchmark in google cloud, using cloud run and cloud sql database, both with lower possible specifications.
As you can see, we kept an average of 700 requests/s and a good availability, even if with the latency between my computed and cloud services being accounted in this graph.

![image](https://user-images.githubusercontent.com/34237492/118379403-64964600-b5da-11eb-9e11-25c92024986d.png)

Another great aspect is that, comparing with the python login, our docker image is almost 10x smaller (15Mb). 

## gRPC
From version 2.0.0 on, we start using gRPC protocol. 
The HTTP runs on top of the gRPC layer, using a reversed proxy. That lead to a small gain in the availability without any performance loss.

In the gRPC server we got a 10x performance boost, compared to the HTTP benchmarks:

![image](https://user-images.githubusercontent.com/34237492/118568814-e45a1700-b778-11eb-8b79-ddc26dde487c.png)

## Issues

We use the [issue tracker on GitHub](https://github.com/opentibiabr/login-server/issues). Everyone who is watching the repository gets notified by e-mail when there is an activity, so be mindful about comments that add no value (e.g. "+1"). 

We are willing to improve the login server with more features, so feel free to create issues with features requests and ideas, only bug fixes.

If you'd need an issue/feature to be prioritized, you should either do it yourself and submit a pull request, or place a bounty.

## Pull requests

Before [creating a pull request](https://github.com/opentibiabr/login-server/pulls) please keep in mind:

* Set one single scope in your pull request. Focus help us review and things to ship faster. Too many things on the same Pull Request make it harder to review, harder to test and hard to move on.
* Add tests. Pull Requests without tests **won't** be approved.
* Your code must follow go [standard golang format patterns](https://golang.org/doc/effective_go#formatting).
* There are people that doesn't play the game on the official server, so explain your changes to help understand what are you changing and why.
* Avoid opening a Pull Request to just update minor typo or comments. Try attaching those to other PRs with meaningful content.

## Special Thanks

* our partners
* our crew (majesty, gpedro, eduardo dantas, foot, lucas)

## **Sponsors**

If you want to sponsor here, join on discord and send a message for one of our administrators.

## Partners

[![Supported by OTServ Brasil](https://raw.githubusercontent.com/otbr/otserv-brasil/main/otbr.png)](https://forums.otserv.com.br)
