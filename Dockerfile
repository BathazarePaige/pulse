# Deux images depuis un seul Dockerfile :
#   docker build --target web    -t pulse-web .     → l'application (next start, standalone)
#   docker build --target worker -t pulse-worker .  → le worker et les migrations
# Le worker sert aussi pour la migration au déploiement : docker run pulse-worker npm run migrate

FROM node:22-alpine AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci

FROM deps AS build
COPY . .
ENV NEXT_TELEMETRY_DISABLED=1
RUN npm run build

# L'application : la sortie standalone de Next, sans node_modules complet.
FROM node:22-alpine AS web
WORKDIR /app
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 PORT=3000 HOSTNAME=0.0.0.0
RUN addgroup -S pulse && adduser -S pulse -G pulse
COPY --from=build --chown=pulse:pulse /app/.next/standalone ./
COPY --from=build --chown=pulse:pulse /app/.next/static ./.next/static
COPY --from=build --chown=pulse:pulse /app/public ./public
USER pulse
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s CMD wget -qO- http://127.0.0.1:3000/api/health || exit 1
CMD ["node", "server.js"]

# Le worker (vérifications, alertes, ménage) et les migrations.
FROM deps AS worker
WORKDIR /app
ENV NODE_ENV=production
COPY package.json tsconfig.json ./
COPY migrations ./migrations
COPY scripts ./scripts
COPY src/lib ./src/lib
RUN addgroup -S pulse && adduser -S pulse -G pulse
USER pulse
CMD ["npx", "tsx", "scripts/worker.mts"]
