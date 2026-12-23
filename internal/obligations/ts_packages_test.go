//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func tsUnknownNames(scan tsScan) []string {
	var out []string
	for _, pkg := range tsUnknownPackages(scan) {
		out = append(out, pkg.Name)
	}
	return out
}

func TestTSPackageLoadingFormsKeepFirstLine(t *testing.T) {
	scan := scanTS(t, `import a from 'pkg-a';
import * as b from '@scope/pkg-b/sub/path';
const c = require('pkg-c/lib');
require('pkg-d');
const e = await import('pkg-e');
export { f } from 'pkg-f';
export * from 'pkg-g';
import 'pkg-h';
import again from 'pkg-a/other';
import { type T, value } from 'pkg-i';
`)
	want := []tsUnknownPackage{
		{Name: "pkg-a", Line: 1},
		{Name: "@scope/pkg-b", Line: 2},
		{Name: "pkg-c", Line: 3},
		{Name: "pkg-d", Line: 4},
		{Name: "pkg-e", Line: 5},
		{Name: "pkg-f", Line: 6},
		{Name: "pkg-g", Line: 7},
		{Name: "pkg-h", Line: 8},
		{Name: "pkg-i", Line: 10},
	}
	if got := tsUnknownPackages(scan); !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown packages = %v, want %v", got, want)
	}
}

func TestTSPackageExcludesRelativeBuiltinTypeOnlyReadAndInert(t *testing.T) {
	scan := scanTS(t, `import a from './a';
import b from '../b';
import c from '#internal';
import fs from 'node:fs';
import path from 'path';
import { test } from 'node:test';
import { Database } from 'bun:sqlite';
import type { T } from 'typed-a';
import { type U, type V } from 'typed-b';
export type { W } from 'typed-c';
export { type X } from 'typed-d';
export type * from 'typed-e';
import express from 'express';
import { Command } from 'commander';
import yargs from 'yargs/yargs';
import minimist from 'minimist';
import env from 'envalid';
import { Controller } from '@nestjs/common';
import Link from 'next/link';
import _ from 'lodash/fp';
import chalk from 'chalk';
import { z } from 'zod';
`)
	if got := tsUnknownNames(scan); len(got) != 0 {
		t.Fatalf("excluded imports became unknown packages: %v", got)
	}
}

func TestTSPackagesThatMayHideSurfaceAreUnknown(t *testing.T) {
	scan := scanTS(t, `import fastifyEnv from '@fastify/env';
import { JsonController } from 'routing-controllers';
import { controller } from 'inversify-express-utils';
import { cli } from 'cleye';
import 'dotenv/config';
import createDebug from 'debug';
import cors from 'cors';
import Router from 'express-promise-router';
`)
	want := []string{
		"@fastify/env", "routing-controllers", "inversify-express-utils", "cleye",
		"dotenv", "debug", "cors", "express-promise-router",
	}
	if got := tsUnknownNames(scan); !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown packages = %v, want %v", got, want)
	}
}

func TestTSPackageEnvironmentClientsAreNotInert(t *testing.T) {
	scan := scanTS(t, `import knex from 'knex';
import { Sequelize } from 'sequelize';
import { drizzle } from 'drizzle-orm/node-postgres';
import { MongoClient } from 'mongodb';
import mongoose from 'mongoose';
import styled from 'styled-components';
import nodemailer from 'nodemailer';
import Redis from 'ioredis';
import Database from 'better-sqlite3';
`)
	want := []string{
		"knex", "sequelize", "drizzle-orm", "mongodb", "mongoose", "styled-components", "nodemailer",
	}
	if got := tsUnknownNames(scan); !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown packages = %v, want %v", got, want)
	}
}

func TestTSKnownLibrariesLoadedForEffectAndUsedAreReportedOnce(t *testing.T) {
	env := scanTS(t, `import 'dotenv-flow/config';
const a = process.env.A;
`)
	if got, want := tsFamilyReasons(env, FamilyEnv), []string{"environment is read through dotenv-flow, which has no detector"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env library effect sites = %v, want %v", got, want)
	}
	server := scanTS(t, "require('socket.io');")
	if got, want := tsFamilyReasons(server, FamilyRoute), []string{"routes are declared by socket.io, which has no detector"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("server effect sites = %v, want %v", got, want)
	}
	used := scanTS(t, `import { Module } from '@nestjs/common';
class A { constructor(private m: Module) {} }
const b = new Module();
`)
	if got, want := tsFamilyReasons(used, FamilyRoute), []string{"routes are declared by @nestjs/common, which has no detector"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("used unsupported server sites = %v, want %v", got, want)
	}
	unused := scanTS(t, `import lib from 'convict';`)
	if got := tsEnvReasons(unused); len(got) != 0 {
		t.Fatalf("an unused import became a site: %v", got)
	}
}

func TestTSUnknownPackagesBecomeEvidenceSites(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"name":"fixture","type":"module","dependencies":{"mystery-lib":"1","@repo/own":"1"}}`)
	write("tsconfig.json", `{"compilerOptions":{"baseUrl":".","paths":{"@/*":["src/*"]}}}`)
	write("src/util.ts", "export const value = 1;\n")
	write("packages/own/package.json", `{"name":"@repo/own","type":"module"}`)
	write("packages/own/index.ts", "export const own = 1;\n")
	write("a.ts", `import { one } from "mystery-lib/sub";
import React from "react";
const x = require("mystery-lib/other");
export { x, one };
`)
	write("b.ts", `import { two } from "mystery-lib";
import { own } from "@repo/own";
import { value } from "@/util";
export { two, own, value };
`)

	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	type unresolvedSite struct {
		family string
		site   string
		reason string
	}
	var got []unresolvedSite
	for _, u := range ledger.Unresolved {
		switch u.Family {
		case FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv:
			if strings.Contains(u.Reason, "mystery-lib") || strings.Contains(u.Reason, "react") ||
				strings.Contains(u.Reason, "@repo/own") || strings.Contains(u.Reason, "@/util") {
				got = append(got, unresolvedSite{string(u.Family), u.Site, u.Reason})
			}
		}
	}
	sort.Slice(got, func(i, j int) bool { return got[i].family < got[j].family })
	reason := tsUnknownPackageReason("mystery-lib", 2)
	want := []unresolvedSite{
		{"command", "a.ts:1", reason},
		{"env", "a.ts:1", reason},
		{"flag", "a.ts:1", reason},
		{"route", "a.ts:1", reason},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown package evidence = %#v, want %#v", got, want)
	}
}
