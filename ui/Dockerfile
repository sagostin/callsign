# UI Dockerfile for CallSign
# Multi-stage build: dev stage for development, run stage for production

# Development stage
FROM node:20-alpine AS dev

WORKDIR /app

# Copy package files
COPY package*.json ./
RUN npm ci

# Copy source code
COPY . .

# Expose Vite dev server port
EXPOSE 5173

# Run Vite dev server (host mode for Docker)
CMD ["npm", "run", "dev", "--", "--host", "0.0.0.0", "--port", "5173"]

# ============================================================================
# Production Build
# ============================================================================

# Stage 1: Build
FROM node:20-alpine AS build
WORKDIR /app
COPY package*.json ./
RUN npm ci
COPY . .
RUN npm run build

# Stage 2: Production serve
# Port 4173: 3000 is taken by Grafana in host network mode.
# Point Caddy at 127.0.0.1:4173 when using this stage.
FROM node:20-alpine AS run
WORKDIR /app
# Install serve to host the built SPA with history mode fallback
RUN npm install -g serve@14
COPY --from=build /app/dist /app/dist
EXPOSE 4173
CMD ["serve", "-s", "/app/dist", "-l", "4173"]
